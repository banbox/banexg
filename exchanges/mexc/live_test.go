package mexc

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg/log"
)

// Live smoke tests hit MEXC's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *MEXC {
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

var liveSymbols = []string{"BTC/USDT", "BTC/USDT:USDT", "BTC/USD:BTC"}

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range liveSymbols {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		t.Logf("%s id=%s cs=%v prec=%+v amt=%+v", sym, m.ID, m.ContractSize, *m.Precision, m.Limits.Amount)
		if m.ID == "" || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("bad market %+v", m)
		}
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range liveSymbols {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 {
			t.Fatalf("%s ticker: %v %+v", sym, err, tk)
		}
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) == 0 || len(ks) > 5 || ks[0].Close <= 0 {
			t.Fatalf("%s ohlcv: %v %d", sym, err, len(ks))
		}
		since := time.Now().Add(-6 * time.Hour).UnixMilli()
		ks2, err := exg.FetchOHLCV(sym, "1h", since, 3, nil)
		if err != nil || len(ks2) == 0 || ks2[0].Time < since-3600000 {
			t.Fatalf("%s ohlcv since: %v %v", sym, err, ks2)
		}
		ob, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || len(ob.Bids.Price) == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
			t.Fatalf("%s book: %v %+v", sym, err, ob)
		}
		t.Logf("%s last=%v bid=%v ask=%v klines=%d", sym, tk.Last, ob.Bids.Price[0], ob.Asks.Price[0], len(ks))
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) < 100 {
		t.Fatalf("spot tickers: %v %d", err, len(all))
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	f, err := exg.FetchFundingRate("BTC/USDT:USDT", nil)
	if err != nil || f.Interval == "" || f.FundingTimestamp <= 0 {
		t.Fatalf("funding: %v %+v", err, f)
	}
	hist, err := exg.FetchFundingRateHistory("BTC/USDT:USDT", 0, 5, nil)
	if err != nil || len(hist) != 5 {
		t.Fatalf("history: %v %d", err, len(hist))
	}
	all, err := exg.FetchFundingRates(nil, nil)
	if err != nil || len(all) == 0 {
		t.Fatalf("funding rates: %v %d", err, len(all))
	}
}

// TestLive_Streams runs the public streams of spot and a linear contract against the real servers.
func TestLive_Streams(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	for _, sym := range []string{"BTC/USDT", "BTC/USDT:USDT"} {
		trades, err := exg.WatchTrades([]string{sym}, nil)
		if err != nil {
			t.Fatal(err)
		}
		candles, err := exg.WatchOHLCVs([][2]string{{sym, "1m"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		snaps, err := exg.WatchOrderBooks([]string{sym}, 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		tr := liveRecv(t, trades, sym+" trade")
		k := liveRecv(t, candles, sym+" kline")
		sb := liveRecv(t, snaps, sym+" snapshot book")
		if tr.Price <= 0 || tr.Amount <= 0 || k.Close <= 0 || k.TimeFrame != "1m" || len(sb.Asks.Price) != 5 || sb.Bids.Price[0] >= sb.Asks.Price[0] {
			t.Fatalf("%s: trade %+v kline %+v book %v %v", sym, tr, k, sb.Asks.Price, sb.Bids.Price)
		}
		t.Logf("%s trade %+v kline close=%v vol=%v book %v/%v", sym, *tr, k.Close, k.Volume, sb.Bids.Price[0], sb.Asks.Price[0])
		if err = exg.UnWatchOrderBooks([]string{sym}, nil); err != nil {
			t.Fatal(err)
		}
		// incremental book: aligned with the REST snapshot, versions only grow and the book never crosses
		books, err := exg.WatchOrderBooks([]string{sym}, 200, nil)
		if err != nil {
			t.Fatal(err)
		}
		var last int64
		for i := 0; i < 50; i++ {
			b := liveRecv(t, books, sym+" incremental book") // the book is shared with the stream: read under its locks
			b.Asks.Lock.Lock()
			b.Bids.Lock.Lock()
			if b.Nonce < last || b.Bids.Price[0] >= b.Asks.Price[0] || len(b.Asks.Price) > 200 {
				t.Fatalf("%s: bad book nonce %d after %d: %v %v", sym, b.Nonce, last, b.Bids.Price[0], b.Asks.Price[0])
			}
			last = b.Nonce
			b.Bids.Lock.Unlock()
			b.Asks.Lock.Unlock()
		}
		t.Logf("%s incremental book ok, nonce %d", sym, last)
		if err = exg.UnWatchOrderBooks([]string{sym}, nil); err != nil {
			t.Fatal(err)
		}
		if err = exg.UnWatchTrades([]string{sym}, nil); err != nil {
			t.Fatal(err)
		}
		if err = exg.UnWatchOHLCVs([][2]string{{sym, "1m"}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	marks, err := exg.WatchMarkPrices([]string{"BTC/USDT:USDT"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := liveRecv(t, marks, "mark price"); p["BTC/USDT:USDT"] <= 0 {
		t.Fatalf("mark: %v", p)
	}
}

func liveRecv[T any](t *testing.T, ch chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
	}
	panic("unreachable")
}

// TestLive_SpotSpreadsOverConnections subscribes more spot streams than one connection takes (30): the server
// accepts them on a second connection and both deliver data.
func TestLive_SpotSpreadsOverConnections(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	var symbols []string
	for _, m := range exg.Markets {
		if m.Spot && m.Quote == "USDT" && m.Active && len(symbols) < 40 {
			symbols = append(symbols, m.Symbol)
		}
	}
	trades, err := exg.WatchTrades(symbols, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, err := exg.wsClient("spot", "")
	if err != nil {
		t.Fatal(err)
	}
	conns, lock := client.LockConns()
	n := len(conns)
	lock.Unlock()
	if n != 2 {
		t.Fatalf("40 subscriptions should use 2 connections, got %d", n)
	}
	seen := map[string]bool{}
	deadline := time.After(40 * time.Second)
	for len(seen) < 5 {
		select {
		case tr := <-trades:
			seen[tr.Symbol] = true
		case <-deadline:
			t.Fatalf("only %d symbols traded in 40s: %v", len(seen), seen)
		}
	}
}
