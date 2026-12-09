package bitget

import (
	"math"
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// Live smoke tests hit the public endpoints of Bitget (no keys needed).
// Run: BANEXG_LIVE=1 GOTOOLCHAIN=go1.24.6 go test ./bitget -run TestLive -v
func liveExchange(t *testing.T, opts map[string]interface{}) *Bitget {
	t.Helper()
	if os.Getenv("BANEXG_LIVE") == "" {
		t.Skip("set BANEXG_LIVE=1 to run live public API tests")
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new bitget: %v", err)
	}
	return exg
}

func TestLiveMarkets(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptCareMarkets: []string{"spot", "linear", "inverse"}})
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatalf("load markets: %v", err)
	}
	counts := map[string]int{}
	for _, m := range markets {
		counts[m.Type]++
	}
	t.Logf("markets: %d %v", len(markets), counts)
	for _, sym := range []string{"BTC/USDT", "BTC/USDT:USDT", "BTC/USDC:USDC"} {
		m, ok := markets[sym]
		if !ok {
			t.Fatalf("missing market %s", sym)
		}
		t.Logf("%s id=%s type=%s active=%v prec=%+v limits amt=%+v cost=%+v lev=%+v fee=%v/%v settle=%s info=%v",
			sym, m.ID, m.Type, m.Active, *m.Precision, m.Limits.Amount, m.Limits.Cost, m.Limits.Leverage, m.Maker, m.Taker, m.Settle, m.Info)
		if m.Precision.Price <= 0 || m.Precision.Amount <= 0 {
			t.Fatalf("bad precision for %s", sym)
		}
	}
}

func TestLivePublicData(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptCareMarkets: []string{"spot", "linear"}})
	for _, sym := range []string{"BTC/USDT", "BTC/USDT:USDT"} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 || tk.Symbol != sym || tk.High < tk.Low {
			t.Fatalf("ticker %s: %v %+v", sym, err, tk)
		}
		t.Logf("ticker %s last=%v bid=%v ask=%v pct=%.2f mark=%v vol=%v", sym, tk.Last, tk.Bid, tk.Ask, tk.Percentage, tk.MarkPrice, tk.BaseVolume)
		for _, limit := range []int{3, 20} {
			ob, err := exg.FetchOrderBook(sym, limit, nil)
			if err != nil || ob.Asks.Depth == 0 || ob.Bids.Depth == 0 || len(ob.Asks.Price) > limit {
				t.Fatalf("orderbook %s/%d: %v %+v", sym, limit, err, ob)
			}
			if ob.Asks.Price[0] <= ob.Bids.Price[0] {
				t.Fatalf("crossed book %s", sym)
			}
		}
		kl, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(kl) != 5 || kl[0].Time >= kl[4].Time || kl[0].Volume <= 0 {
			t.Fatalf("ohlcv %s: %v %+v", sym, err, kl)
		}
		// forward paging over old data through the history endpoint
		since := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
		since -= since % 3600000
		kl, err = exg.FetchOHLCV(sym, "1h", since, 450, nil)
		if err != nil || len(kl) != 450 || kl[0].Time != since || kl[449].Time != since+449*3600000 {
			t.Fatalf("paged ohlcv %s: %v n=%d", sym, err, len(kl))
		}
		for i := 1; i < len(kl); i++ {
			if kl[i].Time-kl[i-1].Time != 3600000 {
				t.Fatalf("hole in paged ohlcv at %d", i)
			}
		}
		// recent window with since
		since = time.Now().Add(-10 * time.Hour).UnixMilli()
		kl, err = exg.FetchOHLCV(sym, "1m", since, 100, nil)
		if err != nil || len(kl) == 0 || kl[0].Time < since-60000 || kl[0].Time > since+60000 {
			t.Fatalf("recent since ohlcv %s: %v n=%d", sym, err, len(kl))
		}
		t.Logf("%s ohlcv ok, recent since first=%d since=%d n=%d", sym, kl[0].Time, since, len(kl))
	}
	swap := "BTC/USDT:USDT"
	for _, price := range []string{"mark", "index"} {
		kl, err := exg.FetchOHLCV(swap, "1h", 0, 3, map[string]interface{}{banexg.ParamPriceType: price})
		if err != nil || len(kl) != 3 || kl[0].Close <= 0 {
			t.Fatalf("%s kline: %v %+v", price, err, kl)
		}
	}
	fr, err := exg.FetchFundingRate(swap, nil)
	if err != nil || fr.NextFundingTimestamp <= 0 || fr.Symbol != swap {
		t.Fatalf("funding rate: %v %+v", err, fr)
	}
	t.Logf("funding %v next=%d interval=%s", fr.FundingRate, fr.NextFundingTimestamp, fr.Interval)
	frs, err := exg.FetchFundingRates(nil, map[string]interface{}{banexg.ParamMarket: "linear"})
	if err != nil || len(frs) < 100 {
		t.Fatalf("funding rates: %v n=%d", err, len(frs))
	}
	hist, err := exg.FetchFundingRateHistory(swap, 0, 5, nil)
	if err != nil || len(hist) != 5 || hist[0].Timestamp >= hist[4].Timestamp {
		t.Fatalf("funding history: %v %+v", err, hist)
	}
	since := time.Now().Add(-40 * 24 * time.Hour).UnixMilli()
	hist, err = exg.FetchFundingRateHistory(swap, since, 0, nil)
	if err != nil || len(hist) < 100 || hist[0].Timestamp < since {
		t.Fatalf("funding history since: %v n=%d", err, len(hist))
	}
	t.Logf("funding history since 40d: %d rows", len(hist))
	tks, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: "linear"})
	if err != nil || len(tks) < 100 {
		t.Fatalf("tickers: %v n=%d", err, len(tks))
	}
	prices, err := banexgtest.PriceMap(exg, "BTC/USDT:USDT", nil)
	if err != nil || prices["BTC/USDT:USDT"] <= 0 {
		t.Fatalf("ticker price: %v %v", err, prices)
	}
	lasts, err := banexg.LastPrices(exg, []string{"BTC/USDT", "ETH/USDT"}, nil)
	if err != nil || len(lasts) != 2 {
		t.Fatalf("last prices: %v %+v", err, lasts)
	}
	margin, err := exg.CalcMaintMargin(swap, 1000000)
	if err != nil || margin <= 0 {
		t.Fatalf("maint margin: %v %v", err, margin)
	}
	_, maxLev := exg.GetLeverage(swap, 1000, "")
	t.Logf("maint margin(1e6)=%v maxLev(1000)=%v", margin, maxLev)
	if maxLev < 100 {
		t.Fatalf("unexpected max leverage %v", maxLev)
	}
}

func TestLivePublicWs(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptCareMarkets: []string{"spot", "linear"}})
	defer exg.Close()
	books, err := exg.WatchOrderBooks([]string{"BTC/USDT:USDT", "BTC/USDT"}, 0, nil)
	if err != nil {
		t.Fatalf("watch books: %v", err)
	}
	trades, err := exg.WatchTrades([]string{"BTC/USDT:USDT", "ETH/USDT"}, nil)
	if err != nil {
		t.Fatalf("watch trades: %v", err)
	}
	marks, err := exg.WatchMarkPrices([]string{"BTC/USDT:USDT"}, nil)
	if err != nil {
		t.Fatalf("watch marks: %v", err)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{"BTC/USDT:USDT", "1m"}}, nil)
	if err != nil {
		t.Fatalf("watch ohlcv: %v", err)
	}
	seenBooks, seenTrades, seenMark, seenKline := map[string]int{}, 0, 0, 0
	deadline := time.After(25 * time.Second)
	for seenMark == 0 || seenKline == 0 || seenTrades == 0 || len(seenBooks) < 2 || seenBooks["BTC/USDT:USDT"] < 5 {
		select {
		case b := <-books:
			seenBooks[b.Symbol]++
			// the pushed book is updated by the ws goroutine: read it through the locked accessors
			ask, _ := b.Asks.Level(0)
			bid, _ := b.Bids.Level(0)
			if b.Asks.Depth == 0 || ask <= 0 || bid <= 0 || ask <= bid {
				t.Fatalf("bad ws book %s ask=%v bid=%v", b.Symbol, ask, bid)
			}
		case tr := <-trades:
			seenTrades++
			if tr.Price <= 0 || tr.Amount <= 0 || (tr.Side != "buy" && tr.Side != "sell") {
				t.Fatalf("bad ws trade %+v", tr)
			}
		case m := <-marks:
			seenMark++
			if m["BTC/USDT:USDT"] <= 0 {
				t.Fatalf("bad ws mark %v", m)
			}
		case k := <-klines:
			seenKline++
			if k.Symbol != "BTC/USDT:USDT" || k.TimeFrame != "1m" || k.Close <= 0 {
				t.Fatalf("bad ws kline %+v", k)
			}
		case <-deadline:
			t.Fatalf("timeout: books=%v trades=%d mark=%d kline=%d", seenBooks, seenTrades, seenMark, seenKline)
		}
	}
	t.Logf("ws ok: books=%v trades=%d mark=%d kline=%d", seenBooks, seenTrades, seenMark, seenKline)
	// the maintained incremental book must stay close to the REST top of book
	tk, err := exg.FetchTicker("BTC/USDT:USDT", nil)
	if err != nil {
		t.Fatalf("ticker: %v", err)
	}
	exg.OdBookLock.Lock()
	wsBook := exg.OrderBooks["BTC/USDT:USDT"]
	exg.OdBookLock.Unlock()
	wsBid, _ := wsBook.Bids.Level(0)
	wsAsk, _ := wsBook.Asks.Level(0)
	if math.Abs(wsBid-tk.Bid)/tk.Bid > 0.001 || math.Abs(wsAsk-tk.Ask)/tk.Ask > 0.001 {
		t.Fatalf("ws book drifted: ws %v/%v rest %v/%v", wsBid, wsAsk, tk.Bid, tk.Ask)
	}
	if err := exg.UnWatchOrderBooks([]string{"BTC/USDT"}, nil); err != nil {
		t.Fatalf("unwatch books: %v", err)
	}
	time.Sleep(time.Second)
	for len(books) > 0 {
		<-books
	}
	timer := time.After(3 * time.Second)
	for done := false; !done; {
		select {
		case b := <-books:
			if b.Symbol == "BTC/USDT" {
				t.Fatalf("book of BTC/USDT still pushed after unwatch")
			}
		case <-timer:
			done = true
		}
	}
}
