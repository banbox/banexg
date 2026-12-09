package cryptocom

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Crypto.com public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Cryptocom {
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
	t.Cleanup(func() { exg.Close() })
	return exg
}

const (
	liveSpot = "BTC/USDT"
	livePerp = "BTC/USD:USD"
)

func TestLive_MarketsAndTickers(t *testing.T) {
	exg := liveExchange(t)
	count := map[string]int{}
	for _, m := range exg.Markets {
		count[m.Type]++
	}
	if count["spot"] == 0 || count["linear"] == 0 || exg.Markets[liveSpot] == nil || exg.Markets[livePerp] == nil {
		t.Fatalf("markets %v", count)
	}
	tk, err := exg.FetchTicker(livePerp, nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid {
		t.Fatalf("ticker %v %+v", err, tk)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) < 10 {
		t.Fatalf("tickers %v %d", err, len(all))
	}
	if prices, err := banexgtest.PriceMap(exg, liveSpot, nil); err != nil || prices[liveSpot] <= 0 {
		t.Fatalf("price %v %v", err, prices)
	}
}

func TestLive_OHLCVBookFunding(t *testing.T) {
	exg := liveExchange(t)
	ks, err := exg.FetchOHLCV(livePerp, "1h", 0, 500, nil) // spans two requests
	if err != nil || len(ks) < 300 {
		t.Fatalf("ohlcv %v %d", err, len(ks))
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time-ks[i-1].Time != 3600000 {
			t.Fatalf("gap at %d: %d -> %d", i, ks[i-1].Time, ks[i].Time)
		}
	}
	since := time.Now().UnixMilli() - 10*3600000
	if ks, err = exg.FetchOHLCV(liveSpot, "1h", since, 5, nil); err != nil || len(ks) == 0 || ks[0].Time < since-3600000 {
		t.Fatalf("since ohlcv %v %v", err, ks)
	}
	ob, err := exg.FetchOrderBook(liveSpot, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	bp, _ := ob.Bids.Level(0)
	ap, _ := ob.Asks.Level(0)
	if bp <= 0 || ap <= bp {
		t.Fatalf("crossed book %v/%v", bp, ap)
	}
	fr, err := exg.FetchFundingRate(livePerp, nil)
	if err != nil || fr.Timestamp <= 0 {
		t.Fatalf("funding %v %+v", err, fr)
	}
	hist, err := exg.FetchFundingRateHistory(livePerp, 0, 5, nil)
	if err != nil || len(hist) == 0 || len(hist) > 5 || (len(hist) > 1 && hist[0].Timestamp >= hist[1].Timestamp) {
		t.Fatalf("funding history %v %v", err, hist)
	}
}

func TestLive_PrivateWithoutKeys(t *testing.T) {
	exg := liveExchange(t)
	if _, err := exg.FetchBalance(nil); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("expected account error, got %v", err)
	}
	bad, err := New(map[string]interface{}{banexg.OptApiKey: "invalid", banexg.OptApiSecret: "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.FetchBalance(nil); err == nil || err.Code == errs.CodeExecutionUnknown {
		t.Fatalf("invalid keys must map to a definite error, got %v", err)
	} else {
		t.Logf("invalid key error: %v", err)
	}
}

func TestLive_Streams(t *testing.T) {
	exg := liveExchange(t)
	books, err := exg.WatchOrderBooks([]string{livePerp, liveSpot}, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{livePerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{livePerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{livePerp, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	timeout := time.After(60 * time.Second)
	// books and marks arrive immediately; trades and candles depend on the market, so they are optional
	for seen["book"] < 20 || seen["mark"] < 1 {
		select {
		case b := <-books:
			bp, _ := b.Bids.Level(0)
			ap, _ := b.Asks.Level(0)
			if bp <= 0 || ap <= bp {
				t.Fatalf("crossed book %s %v/%v", b.Symbol, bp, ap)
			}
			seen["book"]++
		case m := <-marks:
			if m[livePerp] <= 0 {
				t.Fatalf("mark %v", m)
			}
			seen["mark"]++
		case <-trades:
			seen["trade"]++
		case <-candles:
			seen["candle"]++
		case <-timeout:
			t.Fatalf("timeout, received %v", seen)
		}
	}
	t.Logf("received %v", seen)
	if err = exg.UnWatchOrderBooks([]string{livePerp, liveSpot}, nil); err != nil {
		t.Fatal(err)
	}
}
