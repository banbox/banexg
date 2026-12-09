package kraken

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Kraken's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Kraken {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

const (
	symSpot = "BTC/USD"
	symPerp = "BTC/USD:USD"
)

// topOfBook reads the best prices under the side locks: ws books are shared and updated in place.
func topOfBook(b *banexg.OrderBook) (float64, float64, int) {
	b.Asks.Lock.Lock()
	defer b.Asks.Lock.Unlock()
	b.Bids.Lock.Lock()
	defer b.Bids.Lock.Unlock()
	return b.Bids.Price[0], b.Asks.Price[0], len(b.Bids.Price)
}

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symPerp, "ETH/BTC", "DOGE/USD"} {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		t.Logf("%s id=%s type=%s cs=%v prec=%+v amt=%+v active=%v taker=%v maker=%v", sym, m.ID, m.Type, m.ContractSize, *m.Precision, m.Limits.Amount, m.Active, m.Taker, m.Maker)
		if m.ID == "" || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("bad market %+v", m)
		}
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symPerp} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.BaseVolume <= 0 {
			t.Fatalf("ticker %s: %v %+v", sym, err, tk)
		}
		t.Logf("ticker %s last=%v bid=%v ask=%v baseVol=%v quoteVol=%v pct=%v mark=%v", sym, tk.Last, tk.Bid, tk.Ask, tk.BaseVolume, tk.QuoteVolume, tk.Percentage, tk.MarkPrice)
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low {
			t.Fatalf("ohlcv %s: %v %v", sym, err, ks)
		}
		t.Logf("ohlcv %s first=%+v", sym, *ks[0])
		since := time.Now().Add(-48*time.Hour).UnixMilli() / 3600000 * 3600000
		ks, err = exg.FetchOHLCV(sym, "1h", since, 0, nil)
		if err != nil || len(ks) < 40 || ks[0].Time != since {
			t.Fatalf("ohlcv since %s: %v len=%d first=%v", sym, err, len(ks), ks[0])
		}
		ob, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || ob.Asks.Depth != 5 || len(ob.Asks.Price) != 5 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
			t.Fatalf("book %s: %v %+v", sym, err, ob)
		}
		t.Logf("book %s bid=%v/%v ask=%v/%v ts=%v", sym, ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0], ob.TimeStamp)
	}
	for _, price := range []string{"mark", "index"} {
		mk, err := exg.FetchOHLCV(symPerp, "1h", 0, 3, map[string]interface{}{banexg.ParamPriceType: price})
		if err != nil || len(mk) != 3 {
			t.Fatalf("%s klines: %v", price, err)
		}
	}
	spotAll, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || len(spotAll) < 300 {
		t.Fatalf("all spot tickers: %v len=%d", err, len(spotAll))
	}
	perpAll, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(perpAll) < 50 {
		t.Fatalf("all linear tickers: %v len=%d", err, len(perpAll))
	}
	two, err := exg.FetchTickers([]string{symSpot, "ETH/USD"}, nil)
	if err != nil || len(two) != 2 {
		t.Fatalf("two tickers: %v %v", err, two)
	}
	px, err := banexgtest.PriceMap(exg, symSpot, nil)
	if err != nil || px[symSpot] <= 0 {
		t.Fatalf("ticker price: %v %v", err, px)
	}
	lp, err := banexg.LastPrices(exg, []string{symSpot, symPerp}, nil)
	if err != nil || len(lp) != 2 {
		t.Fatalf("last prices: %v %v", err, lp)
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate(symPerp, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.Interval != "1h" {
		t.Fatalf("funding rate: %v %+v", err, fr)
	}
	t.Logf("funding %+v", *fr)
	all, err := exg.FetchFundingRates([]string{symPerp, "ETH/USD:USD"}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("funding rates: %v %v", err, all)
	}
	since := time.Now().Add(-5 * 24 * time.Hour).UnixMilli()
	his, err := exg.FetchFundingRateHistory(symPerp, since, 0, nil)
	if err != nil || len(his) < 50 || his[0].Timestamp > his[len(his)-1].Timestamp {
		t.Fatalf("funding history: %v len=%d", err, len(his))
	}
	t.Logf("funding history n=%d first=%+v", len(his), *his[0])
}

// TestLive_Ws also validates the Spot order book checksum and the futures sequence handling against the live feeds.
func TestLive_Ws(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	bookS, err := exg.WatchOrderBooks([]string{symSpot}, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	bookL, err := exg.WatchOrderBooks([]string{symPerp}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	tradesS, err := exg.WatchTrades([]string{symSpot}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tradesL, err := exg.WatchTrades([]string{symPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{symSpot, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{symPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(25 * time.Second)
	var nBookS, nBookL int
	var gotTS, gotTL, gotC, gotM bool
	for nBookS < 40 || nBookL < 40 || !(gotTS && gotTL && gotC && gotM) {
		select {
		case b := <-bookS:
			if bid, ask, n := topOfBook(b); b.Symbol != symSpot || bid >= ask || n > 10 {
				t.Fatalf("bad spot book %v %v %d", bid, ask, n)
			}
			nBookS++
		case b := <-bookL:
			if bid, ask, _ := topOfBook(b); b.Symbol != symPerp || bid >= ask {
				t.Fatalf("bad futures book %v %v", bid, ask)
			}
			nBookL++
		case tr := <-tradesS:
			gotTS = tr.Symbol == symSpot && tr.Price > 0 && tr.Amount > 0 && (tr.Side == "buy" || tr.Side == "sell")
		case tr := <-tradesL:
			gotTL = tr.Symbol == symPerp && tr.Price > 0 && tr.Amount > 0 && (tr.Side == "buy" || tr.Side == "sell")
			t.Logf("ws futures trade %+v", *tr)
		case c := <-candles:
			gotC = c.Symbol == symSpot && c.TimeFrame == "1m" && c.Close > 0 && c.Time > 0
			t.Logf("ws candle %+v", *c)
		case m := <-marks:
			gotM = m[symPerp] > 0
		case <-timeout:
			t.Fatalf("ws timeout: spotBooks=%d futBooks=%d tradesS=%v tradesL=%v candles=%v mark=%v", nBookS, nBookL, gotTS, gotTL, gotC, gotM)
		}
	}
	if n := exg.bookResubs.Load(); n != 0 {
		t.Fatalf("order book checksum/sequence mismatches: %d", n)
	}
	if err := exg.UnWatchTrades([]string{symPerp}, nil); err != nil {
		t.Fatal(err)
	}
	if err := exg.UnWatchOrderBooks([]string{symSpot}, nil); err != nil {
		t.Fatal(err)
	}
}
