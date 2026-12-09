package bingx

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg/log"
)

// Live smoke tests hit BingX's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *BingX {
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
	symSpot = "BTC/USDT"
	symLin  = "BTC/USDT:USDT"
)

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symLin} {
		m, err := exg.GetMarket(sym)
		if err != nil || m.ID == "" || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("%s: %+v %v", sym, m, err)
		}
		t.Logf("%s id=%s prec=%+v amt=%+v", sym, m.ID, *m.Precision, m.Limits.Amount)
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symLin} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 {
			t.Fatalf("%s ticker %+v %v", sym, tk, err)
		}
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].Close <= 0 {
			t.Fatalf("%s ohlcv %v %v", sym, ks, err)
		}
		days, err := exg.FetchOHLCV(sym, "1d", 0, 3, nil)
		if err != nil || len(days) != 3 || days[0].Time%86400000 != 0 {
			t.Fatalf("%s daily candles must open at 00:00 UTC: %v %v", sym, days, err)
		}
		book, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || len(book.Bids.Price) == 0 || len(book.Asks.Price) == 0 || book.Bids.Price[0] >= book.Asks.Price[0] {
			t.Fatalf("%s book %+v %v", sym, book, err)
		}
		t.Logf("%s last=%v klines=%d bid=%v ask=%v", sym, tk.Last, len(ks), book.Bids.Price[0], book.Asks.Price[0])
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate(symLin, nil)
	if err != nil || fr.NextFundingTimestamp <= 0 {
		t.Fatalf("funding %+v %v", fr, err)
	}
	hist, err := exg.FetchFundingRateHistory(symLin, 0, 5, nil)
	if err != nil || len(hist) == 0 {
		t.Fatalf("history %v %v", hist, err)
	}
}

// TestLive_BadKey shows signed requests reach the private endpoints and are rejected as key errors.
func TestLive_BadKey(t *testing.T) {
	liveExchange(t)
	exg, err := New(map[string]interface{}{"ApiKey": "badkey", "ApiSecret": "badsecret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []map[string]interface{}{nil, {"market": "linear"}} {
		_, err = exg.FetchBalance(p)
		t.Logf("balance %v: %v", p, err)
		if err == nil {
			t.Fatal("expected error")
		}
	}
}

func TestLive_Ws(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	bookS, err := exg.WatchOrderBooks([]string{symSpot}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	bookL, err := exg.WatchOrderBooks([]string{symLin}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{symLin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{symLin, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(25 * time.Second)
	var gotS, gotL, gotT, gotC bool
	for !(gotS && gotL && gotT && gotC) {
		select {
		case b := <-bookS:
			gotS = b.Symbol == symSpot && b.Bids.Price[0] < b.Asks.Price[0]
		case b := <-bookL:
			gotL = b.Symbol == symLin && b.Bids.Price[0] < b.Asks.Price[0]
		case tr := <-trades:
			gotT = tr.Symbol == symLin && tr.Price > 0 && tr.Amount > 0
			t.Logf("ws trade %+v", *tr)
		case c := <-candles:
			gotC = c.Symbol == symLin && c.TimeFrame == "1m" && c.Close > 0
		case <-timeout:
			t.Fatalf("ws timeout: spot=%v lin=%v trades=%v candles=%v", gotS, gotL, gotT, gotC)
		}
	}
}
