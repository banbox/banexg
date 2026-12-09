package paradex

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit the public endpoints of Paradex (no keys, no orders). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Paradex {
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
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

const btc = "BTC/USD:USDC"

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.GetMarket(btc)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s id=%s prec=%+v amt=%+v lev=%+v active=%v maker=%v taker=%v", m.Symbol, m.ID, *m.Precision, m.Limits.Amount, m.Limits.Leverage, m.Active, m.Maker, m.Taker)
	if m.ID != "BTC-USD-PERP" || !m.Linear || !m.Swap || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 || m.Limits.Leverage.Max < 2 {
		t.Fatalf("bad market %+v", m)
	}
	t.Logf("markets=%d", len(exg.Markets))
	if len(exg.Markets) < 20 {
		t.Fatalf("too few markets: %d", len(exg.Markets))
	}
}

func TestLive_Tickers(t *testing.T) {
	exg := liveExchange(t)
	// /markets/summary builds bid and ask from separate snapshots, so a quote can be crossed for a moment
	// (observed: bid 47922.6 > ask 47922.3 for several seconds): that is the exchange data, retry a few times.
	var tk *banexg.Ticker
	var err *errs.Error
	for i := 0; i < 5; i++ {
		if tk, err = exg.FetchTicker(btc, nil); err == nil && tk.Bid > 0 && tk.Ask >= tk.Bid {
			break
		}
		if err == nil {
			t.Logf("crossed or empty quote, retry: bid=%v ask=%v", tk.Bid, tk.Ask)
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.MarkPrice <= 0 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) < 20 {
		t.Fatalf("tickers: %v %d", err, len(all))
	}
	fr, err := exg.FetchFundingRate(btc, nil)
	if err != nil || fr.MarkPrice <= 0 {
		t.Fatalf("funding: %v %+v", err, fr)
	}
	t.Logf("last=%v mark=%v rate=%v interval=%s", tk.Last, tk.MarkPrice, fr.FundingRate, fr.Interval)
}

func TestLive_OHLCVBookFunding(t *testing.T) {
	exg := liveExchange(t)
	ks, err := exg.FetchOHLCV(btc, "1h", 0, 30, nil)
	if err != nil || len(ks) < 10 {
		t.Fatalf("ohlcv: %v %d", err, len(ks))
	}
	for i, k := range ks {
		if k.High < k.Low || k.Open > k.High || k.Close < k.Low || k.Volume < 0 || i > 0 && k.Time <= ks[i-1].Time {
			t.Fatalf("bad kline %+v", k)
		}
	}
	// a window longer than the per request cap of the API
	// (buckets without trades are absent, so the count is lower than the span)
	long, err := exg.FetchOHLCV(btc, "5m", time.Now().Add(-5*24*time.Hour).UnixMilli(), 2000, nil)
	if err != nil || len(long) < 500 || long[len(long)-1].Time-long[0].Time < 1000*300000 {
		t.Fatalf("long ohlcv: %v %d", err, len(long))
	}
	for i := 1; i < len(long); i++ {
		if long[i].Time <= long[i-1].Time {
			t.Fatalf("klines must be unique and ascending: %d", i)
		}
	}
	ob, err := exg.FetchOrderBook(btc, 10, nil)
	if err != nil || len(ob.Bids.Price) == 0 || len(ob.Asks.Price) == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
		t.Fatalf("book: %v %+v", err, ob)
	}
	hist, err := exg.FetchFundingRateHistory(btc, 0, 5, nil)
	if err != nil || len(hist) == 0 {
		t.Fatalf("funding history: %v %d", err, len(hist))
	}
}

func TestLive_WatchPublic(t *testing.T) {
	exg := liveExchange(t)
	books, err := exg.WatchOrderBooks([]string{btc}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{btc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ob := <-books:
		ob.Asks.Lock.Lock()
		ob.Bids.Lock.Lock()
		bids, asks := append([]float64(nil), ob.Bids.Price...), append([]float64(nil), ob.Asks.Price...)
		ob.Asks.Lock.Unlock()
		ob.Bids.Lock.Unlock()
		if ob.Symbol != btc || len(bids) == 0 || len(bids) > 5 || len(asks) == 0 || bids[0] >= asks[0] {
			t.Fatalf("bad book %s bids=%v asks=%v", ob.Symbol, bids, asks)
		}
		t.Logf("book bid=%v ask=%v levels=%d", bids[0], asks[0], len(bids))
	case <-time.After(20 * time.Second):
		t.Fatal("no book push")
	}
	select {
	case tr := <-trades:
		t.Logf("trade %+v", *tr)
		if tr.Symbol != btc || tr.Price <= 0 || tr.Amount <= 0 || tr.ID == "" {
			t.Fatalf("bad trade %+v", tr)
		}
	case <-time.After(60 * time.Second):
		t.Log("no trade within 60s (quiet market); the book push proves the sbe path")
	}
	if err = exg.UnWatchTrades([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
}

// TestLive_WatchPublicTestnet checks the SBE channels of the testnet (no keys).
func TestLive_WatchPublicTestnet(t *testing.T) {
	banexgtest.LiveOnly(t)
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	books, err := exg.WatchOrderBooks([]string{btc}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ob := <-books:
		if ob.Symbol != btc || len(ob.Bids.Price) == 0 || len(ob.Asks.Price) == 0 {
			t.Fatalf("bad book %+v", ob)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no book push from the testnet")
	}
}
