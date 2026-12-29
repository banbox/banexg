package binance

import (
	"fmt"
	"math"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Messages captured from the public endpoints for BTCUSD_PERP (COIN-M, 1 contract = 100 USD), BTCUSDT and a BTC
// option. Kline.Volume is base coin, Kline.Quote the quote turnover (inverse: contracts x 100).

func volumeExchange(t *testing.T, handler http.HandlerFunc) (*Binance, *banexg.Market) {
	e := fundingTestExchange(t, handler)
	m := *e.Markets["BTC/USDT:USDT"]
	m.ID, m.Symbol, m.Type, m.Linear, m.Inverse, m.ContractSize = "BTCUSD_PERP", "BTC/USD:BTC", banexg.MarketInverse, false, true, 100
	e.Markets[m.Symbol] = &m
	e.MarketsById[m.ID] = []*banexg.Market{&m}
	return e, &m
}

func checkVolumes(t *testing.T, got *banexg.Kline, volume, quote, buy float64) {
	t.Helper()
	if math.Abs(got.Volume-volume) > 1e-8 || math.Abs(got.Quote-quote) > 1e-5 || math.Abs(got.BuyVolume-buy) > 1e-8 {
		t.Fatalf("volume/quote/buy = %v/%v/%v, want %v/%v/%v", got.Volume, got.Quote, got.BuyVolume, volume, quote, buy)
	}
}

// The Vision CSV row and the REST row of one bar are identical, so both decode to the same kline:
// Volume = column 7 (5.02827938 BTC), Quote = 2364 contracts x 100 = 236400 USD, BuyVolume = column 10.
func TestInverseVisionMatchesRest(t *testing.T) {
	const row = `1797724800000,47022.1,47026.6,46999.3,46999.3,2364,1797724859999,5.02827938,132,1775,3.77539915,0`
	_, m := volumeExchange(t, func(http.ResponseWriter, *http.Request) {})
	vision, err := parseVisionKlines(makeVisionZip(t, "BTCUSD_PERP-1m.csv", []string{row}), 1797724800000, 1797724860000, m)
	if err != nil || len(vision) != 1 {
		t.Fatal(vision, err)
	}
	checkVolumes(t, vision[0], 5.02827938, 236400, 3.77539915)
	rest, err := parseBnbOHLCVFor(m, `[[1797724800000,"47022.1","47026.6","46999.3","46999.3","2364",1797724859999,"5.02827938",132,"1775","3.77539915","0"]]`)
	if err != nil {
		t.Fatal(err)
	}
	checkVolumes(t, rest, 5.02827938, 236400, 3.77539915)
}

func parseBnbOHLCVFor(m *banexg.Market, body string) (*banexg.Kline, *errs.Error) {
	vol, buy, quote, mul := klineColumns(m)
	res, err := parseBnbOHLCV(&banexg.HttpRes{Content: body}, vol, buy, quote, mul)
	if err != nil {
		return nil, err
	}
	return res[0], nil
}

// Streamed candles: dstream v/V are contracts and q/Q coins; on every market "Q" (taker buy) must not overwrite "q".
func TestStreamKlineVolumeUnits(t *testing.T) {
	e, _ := volumeExchange(t, func(http.ResponseWriter, *http.Request) {})
	cases := []struct {
		market, k          string
		volume, quote, buy float64
	}{
		// v=51690 contracts -> quote 5169000 USD; q=108.38770678 BTC, Q=84.19427124 BTC bought
		{banexg.MarketInverse, `{"t":1797974760000,"T":1797974819999,"s":"BTCUSD_PERP","i":"1m","f":1175815786,"L":1175816956,"o":"47566.2","c":"47814.7","h":"47843.6","l":"47522.6","v":"51690","n":1171,"x":false,"q":"108.38770678","V":"40142","Q":"84.19427124","B":"0"}`,
			108.38770678, 5169000, 84.19427124},
		{banexg.MarketLinear, `{"t":1797974760000,"T":1797974819999,"s":"BTCUSDT","i":"1m","f":8569133627,"L":8569166217,"o":"47620.50","c":"47819.70","h":"47920.00","l":"47570.00","v":"1621.300","n":32591,"x":false,"q":"77481020.02720","V":"1066.186","Q":"50958172.56810","B":"0"}`,
			1621.3, 77481020.0272, 1066.186},
	}
	for _, c := range cases {
		client := &banexg.WsClient{MarketType: c.market, SubsKeyStamps: map[string]int64{}}
		out := banexg.GetWsOutChan(e.Exchange, client.Prefix(c.market+"@kline"), func(n int) chan *banexg.PairTFKline {
			return make(chan *banexg.PairTFKline, n)
		}, map[string]interface{}{})
		e.handleOHLCV(client, map[string]string{"e": "kline", "k": c.k})
		select {
		case k := <-out:
			checkVolumes(t, &k.Kline, c.volume, c.quote, c.buy)
		default:
			t.Fatal("no kline emitted")
		}
	}
}

// 24h ticker of BTCUSD_PERP: volume=5549857 contracts -> quoteVolume 554985700 USD, baseVolume as served.
func TestInverseTickerVolumes(t *testing.T) {
	e, m := volumeExchange(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"baseVolume":"12185.0","closeTime":1797974858241,"count":167644,"highPrice":"47874.5","lastPrice":"47796.7","lowPrice":"44566.2","openPrice":"44766.0","openTime":1797888420000,"pair":"BTCUSD","priceChange":"3030.7","priceChangePercent":"6.770","symbol":"BTCUSD_PERP","volume":"5549857","weightedAvgPrice":"45546.62294751"}]`)
	})
	e.Hosts.Prod[HostDApiPublic] = e.Hosts.Prod[HostFApiPrivate]
	res, err := e.FetchTicker(m.Symbol, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.BaseVolume != 12185 || res.QuoteVolume != 554985700 {
		t.Fatalf("base/quote = %v/%v", res.BaseVolume, res.QuoteVolume)
	}
}

// Option klines are arrays in the spot layout: volume 680.97 contracts, amount 6134186.45 USDT.
func TestOptionKlineRows(t *testing.T) {
	_, m := volumeExchange(t, func(http.ResponseWriter, *http.Request) {})
	m.Inverse, m.Option = false, true
	k, err := parseBnbOHLCVFor(m, `[[1796947200000,"9130.000","9300.000","8830.000","9270.000","680.97",1797033599999,"6134186.45000",2295,"647.32","5828693.50000","0"]]`)
	if err != nil {
		t.Fatal(err)
	}
	checkVolumes(t, k, 680.97, 6134186.45, 647.32)
}
