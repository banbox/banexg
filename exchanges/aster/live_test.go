package aster

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Aster's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Aster {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear, banexg.OptProxy: "no"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{"BTC/USDT:USDT", "BTC/USDT"} {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		t.Logf("%s id=%s type=%s prec=%+v active=%v", sym, m.ID, m.Type, *m.Precision, m.Active)
		if m.ID == "" || m.Precision.Price <= 0 {
			t.Fatalf("bad market %+v", m)
		}
	}
	t.Logf("%d markets", len(exg.Markets))
}

func TestLive_MarketData(t *testing.T) {
	exg := liveExchange(t)
	const sym = "BTC/USDT:USDT"
	tk, err := exg.FetchTicker(sym, nil)
	if err != nil || tk.Last <= 0 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	book, err := exg.FetchOrderBook(sym, 5, nil)
	if err != nil || len(book.Bids.Price) == 0 || book.Bids.Price[0] >= book.Asks.Price[0] {
		t.Fatalf("book %+v %v", book, err)
	}
	bars, err := exg.FetchOHLCV(sym, "1h", 0, 10, nil)
	if err != nil || len(bars) == 0 {
		t.Fatalf("ohlcv %d %v", len(bars), err)
	}
	spot, err := exg.FetchOrderBook("BTC/USDT", 5, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || len(spot.Bids.Price) == 0 {
		t.Fatalf("spot book %v", err)
	}
	t.Logf("last=%v bid=%v ask=%v bars=%d", tk.Last, book.Bids.Price[0], book.Asks.Price[0], len(bars))
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate("BTC/USDT:USDT", nil)
	if err != nil || fr.MarkPrice <= 0 {
		t.Fatalf("funding %+v %v", fr, err)
	}
	tks, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(tks) < 10 {
		t.Fatalf("tickers %d %v", len(tks), err)
	}
	t.Logf("mark=%v rate=%v tickers=%d", fr.MarkPrice, fr.FundingRate, len(tks))
}

func TestLive_Ws(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	const sym = "BTC/USDT:USDT"
	books, err := exg.WatchOrderBooks([]string{sym}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(20 * time.Second)
	var gotB, gotT, gotM bool
	for !(gotB && gotT && gotM) {
		select {
		case b := <-books:
			bid, _ := b.Bids.Level(0) // the pushed book keeps being updated: read it through the locked accessors
			ask, _ := b.Asks.Level(0)
			gotB = b.Symbol == sym && bid < ask
		case tr := <-trades:
			gotT = tr.Symbol == sym && tr.Price > 0
		case m := <-marks:
			gotM = m[sym] > 0
		case <-timeout:
			t.Fatalf("ws timeout book=%v trade=%v mark=%v", gotB, gotT, gotM)
		}
	}
}
