package binance

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
)

// dapi premiumIndex answers with an array even when a symbol is given.
func TestFetchFundingRateInverseArrayResponse(t *testing.T) {
	e := fundingTestExchange(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"symbol":"BTCUSD_PERP","pair":"BTCUSD","markPrice":"100.5","lastFundingRate":"0.0001","nextFundingTime":2000,"time":1000}]`)
	})
	e.Hosts.Prod[HostDApiPublic] = e.Hosts.Prod[HostFApiPrivate]
	m := *e.Markets["BTC/USDT:USDT"]
	m.ID, m.Symbol, m.Type, m.Linear, m.Inverse = "BTCUSD_PERP", "BTC/USD:BTC", banexg.MarketInverse, false, true
	e.Markets[m.Symbol] = &m
	e.MarketsById[m.ID] = []*banexg.Market{&m}
	res, err := e.FetchFundingRate(m.Symbol, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Symbol != m.Symbol || res.FundingRate != 0.0001 || res.NextFundingTimestamp != 2000 {
		t.Fatalf("unexpected rate: %+v", res)
	}
}

// Streamed candles must carry the same quote volume, taker buy volume and trade count as REST ones.
func TestHandleOHLCVKeepsVolumeFields(t *testing.T) {
	e := fundingTestExchange(t, func(w http.ResponseWriter, r *http.Request) {})
	client := &banexg.WsClient{MarketType: banexg.MarketLinear, SubsKeyStamps: map[string]int64{}}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("linear@kline"), func(n int) chan *banexg.PairTFKline {
		return make(chan *banexg.PairTFKline, n)
	}, map[string]interface{}{})
	e.handleOHLCV(client, map[string]string{"e": "kline", "k": `{"t":60000,"s":"BTCUSDT","i":"1m","o":"1","c":"2","h":"3","l":"0.5","v":"10","q":"20","V":"4","n":7,"T":119999,"L":9}`})
	select {
	case k := <-out:
		if k.Volume != 10 || k.Quote != 20 || k.BuyVolume != 4 || k.TradeNum != 7 || k.Time != 60000 {
			t.Fatalf("unexpected kline: %+v", k)
		}
	default:
		t.Fatal("no kline emitted")
	}
}
