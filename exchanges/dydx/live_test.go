package dydx

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit the public Indexer endpoints (no keys, no transactions). Run with BANEXG_LIVE=1.
// A transient connect failure is retried once.
func liveExchange(t *testing.T) *Dydx {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	liveRetry(t, func() *errs.Error { _, err := exg.LoadMarkets(false, nil); return err })
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// liveRetry runs fn and repeats it once after a short pause when it fails.
func liveRetry(t *testing.T, fn func() *errs.Error) {
	t.Helper()
	err := fn()
	if err != nil {
		t.Logf("transient failure, retrying once: %v", err)
		time.Sleep(2 * time.Second)
		err = fn()
	}
	if err != nil {
		t.Fatal(err)
	}
}

const btc = "BTC/USDC:USDC"

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.GetMarket(btc)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s id=%s prec=%+v amt=%+v lev=%+v active=%v", m.Symbol, m.ID, *m.Precision, m.Limits.Amount, m.Limits.Leverage, m.Active)
	if m.ID != "BTC-USD" || !m.Linear || !m.Swap || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 || m.Limits.Leverage.Max < 2 {
		t.Fatalf("bad market %+v", m)
	}
	if infoNum(m, "atomicResolution") != -10 || infoNum(m, "stepBaseQuantums") <= 0 || infoNum(m, "subticksPerTick") <= 0 {
		t.Fatalf("missing clob parameters in info: %v", m.Info)
	}
	t.Logf("markets=%d", len(exg.Markets))
	if len(exg.Markets) < 20 {
		t.Fatalf("too few markets: %d", len(exg.Markets))
	}
	for _, mk := range exg.Markets {
		if mk.Info.Map()["status"] == statusFinal {
			t.Fatalf("settled market listed: %s", mk.ID)
		}
	}
}

func TestLive_TickersFunding(t *testing.T) {
	exg := liveExchange(t)
	tk, err := exg.FetchTicker(btc, nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.MarkPrice <= 0 || tk.QuoteVolume < 0 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) < 20 {
		t.Fatalf("tickers: %v %d", err, len(all))
	}
	prices, err := banexgtest.PriceMap(exg, "", nil)
	if err != nil || prices[btc] <= 0 {
		t.Fatalf("prices: %v", err)
	}
	fr, err := exg.FetchFundingRate(btc, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.FundingTimestamp <= time.Now().UnixMilli() || fr.Interval != "1h" {
		t.Fatalf("funding: %v %+v", err, fr)
	}
	hist, err := exg.FetchFundingRateHistory(btc, 0, 5, nil)
	if err != nil || len(hist) != 5 || hist[0].Timestamp >= hist[4].Timestamp {
		t.Fatalf("funding history: %v %d", err, len(hist))
	}
	week, err := exg.FetchFundingRateHistory(btc, time.Now().Add(-150*time.Hour).UnixMilli(), 500, nil)
	if err != nil || len(week) < 140 {
		t.Fatalf("funding history paging: %v %d", err, len(week))
	}
	t.Logf("last=%v bid=%v ask=%v mark=%v rate=%v hist=%d", tk.Last, tk.Bid, tk.Ask, tk.MarkPrice, fr.FundingRate, len(week))
}

func TestLive_OHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	ks, err := exg.FetchOHLCV(btc, "1h", 0, 30, nil)
	if err != nil || len(ks) != 30 {
		t.Fatalf("ohlcv: %v %d", err, len(ks))
	}
	for i, k := range ks {
		if k.High < k.Low || k.Open > k.High || k.Close < k.Low || k.Volume < 0 || i > 0 && k.Time-ks[i-1].Time != 3600000 {
			t.Fatalf("bad kline %d %+v", i, k)
		}
	}
	// more than the 1000 candles of one request, walking backwards with since
	since := time.Now().Add(-30 * time.Hour * 24).UnixMilli()
	long, err := exg.FetchOHLCV(btc, "1m", since, 1500, nil)
	if err != nil || len(long) != 1500 || long[0].Time < since {
		t.Fatalf("long ohlcv: %v %d", err, len(long))
	}
	for i := 1; i < len(long); i++ {
		if long[i].Time-long[i-1].Time != 60000 {
			t.Fatalf("1m candles must be contiguous: %d", i)
		}
	}
	back, err := exg.FetchOHLCV(btc, "1m", 0, 1200, nil)
	if err != nil || len(back) != 1200 {
		t.Fatalf("latest 1200: %v %d", err, len(back))
	}
	ob, err := exg.FetchOrderBook(btc, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	bp, _ := ob.Bids.Level(0)
	ap, _ := ob.Asks.Level(0)
	if bp <= 0 || bp >= ap || len(ob.Bids.Price) > 10 {
		t.Fatalf("book: bid %v ask %v levels %d", bp, ap, len(ob.Bids.Price))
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
	candles, err := exg.WatchOHLCVs([][2]string{{btc, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var first *banexg.OrderBook
	select {
	case first = <-books:
	case <-time.After(30 * time.Second):
		t.Fatal("no book push")
	}
	// keep reading for a while: the book must stay sorted, uncrossed and at most 5 deep
	deadline := time.After(20 * time.Second)
	pushes := 0
loop:
	for {
		select {
		case ob := <-books:
			pushes++
			if ob != first {
				t.Fatal("the pushed book must be the same updated object")
			}
			bp, bs := ob.Bids.Level(0)
			ap, as := ob.Asks.Level(0)
			if bp <= 0 || ap <= 0 || bp >= ap || bs <= 0 || as <= 0 {
				t.Fatalf("crossed or empty book: bid %v@%v ask %v@%v", bp, bs, ap, as)
			}
			ob.Bids.Lock.Lock()
			n := len(ob.Bids.Price)
			for i := 1; i < n; i++ {
				if ob.Bids.Price[i] >= ob.Bids.Price[i-1] {
					ob.Bids.Lock.Unlock()
					t.Fatal("bids not descending")
				}
			}
			ob.Bids.Lock.Unlock()
			if n > 5 {
				t.Fatalf("limit exceeded: %d", n)
			}
		case tr := <-trades:
			t.Logf("trade %s %v@%v", tr.Side, tr.Amount, tr.Price)
			if tr.Symbol != btc || tr.Price <= 0 || tr.Amount <= 0 || tr.ID == "" {
				t.Fatalf("bad trade %+v", tr)
			}
		case c := <-candles:
			t.Logf("candle %d o=%v c=%v", c.Time, c.Open, c.Close)
			if c.Symbol != btc || c.TimeFrame != "1m" || c.Time <= 0 {
				t.Fatalf("bad candle %+v", c)
			}
		case <-deadline:
			break loop
		}
	}
	t.Logf("book pushes in 20s: %d", pushes)
	if pushes < 3 {
		t.Fatalf("too few book pushes: %d", pushes)
	}
	if err = exg.UnWatchTrades([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.UnWatchOrderBooks([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
}

// The account endpoints of the Indexer are public: query a known active address read-only.
func TestLive_AccountReadOnly(t *testing.T) {
	exg := liveExchange(t)
	const addr = "dydx17udqjp3nveac2qwytd4u3q4j7kv9hnm8y0n7yh"
	ro, err := New(map[string]interface{}{banexg.OptApiKey: addr})
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	liveRetry(t, func() *errs.Error { _, err := ro.LoadMarkets(false, nil); return err })
	bal, err := ro.FetchBalance(nil)
	if err != nil || bal.Assets[usdc] == nil {
		t.Fatalf("balance: %v %+v", err, bal)
	}
	if _, err = ro.FetchPositions(nil, nil); err != nil {
		t.Fatalf("positions: %v", err)
	}
	ods, err := ro.FetchOrders("", 0, 20, nil)
	if err != nil || len(ods) == 0 {
		t.Fatalf("orders: %v %d", err, len(ods))
	}
	for i, o := range ods {
		if o.ID == "" || o.Symbol == "" || o.Amount <= 0 || o.Status == "" || i > 0 && o.Timestamp < ods[i-1].Timestamp {
			t.Fatalf("bad order %+v", o)
		}
	}
	one, err := ro.FetchOrder("", ods[0].ID, nil)
	if err != nil || one.ID != ods[0].ID {
		t.Fatalf("order: %v %+v", err, one)
	}
	if _, err = ro.FetchOrder("", "00000000-0000-0000-0000-000000000000", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing order must be CodeOrderNotFound: %v", err)
	}
	fills, err := ro.FetchMyTrades("", 0, 250, nil)
	if err != nil || len(fills) < 2 {
		t.Fatalf("fills: %v %d", err, len(fills))
	}
	for i := 1; i < len(fills); i++ {
		if fills[i].Timestamp < fills[i-1].Timestamp || fills[i].ID == fills[i-1].ID {
			t.Fatalf("fills not ascending/unique at %d", i)
		}
	}
	if _, err = ro.CreateOrder(btc, banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 1000, nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("read-only account must not trade: %v", err)
	}
	_ = exg
	t.Logf("equity=%v orders=%d fills=%d", bal.Total[usdc], len(ods), len(fills))
}
