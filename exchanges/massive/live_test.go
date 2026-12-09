package massive

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit read-only Massive endpoints. Every endpoint needs a key, so they run only with BANEXG_LIVE=1
// and MASSIVE_API_KEY (or POLYGON_API_KEY). Calls that the plan does not include (403) skip instead of failing.
// banexg.OptMinIntervalMs follows MASSIVE_RATE_LIMIT_MS (set 12000 for the free Basic plan: 5 requests a minute).
func liveExchange(t *testing.T) *Massive {
	t.Helper()
	banexgtest.LiveOnly(t)
	key := os.Getenv("MASSIVE_API_KEY")
	if key == "" {
		key = os.Getenv("POLYGON_API_KEY")
	}
	if key == "" {
		t.Skip("massive live tests need an API key in MASSIVE_API_KEY")
	}
	log.Setup("info", "")
	opts := map[string]interface{}{banexg.OptApiKey: key, banexg.OptSymbols: []string{"AAPL.US", "SPY.US"}}
	if os.Getenv("MASSIVE_RATE_LIMIT_MS") == "12000" {
		opts[banexg.OptMinIntervalMs] = int64(12000)
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return exg
}

// skipPlan skips when the plan does not include the endpoint, otherwise fails on errors.
func skipPlan(t *testing.T, what string, err *errs.Error) {
	t.Helper()
	if err == nil {
		return
	}
	if err.Code == errs.CodeForbidden {
		t.Skipf("%s is not included in this plan: %v", what, err.Short())
	}
	t.Fatalf("%s: %v", what, err)
}

func TestLive_MarketsAndBars(t *testing.T) {
	exg := liveExchange(t)
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatalf("markets: %v", err)
	}
	if a := mars["AAPL.US"]; a == nil || a.ExgReal != "XNAS" || a.Asset != banexg.AssetStock || mars["SPY.US"].Asset != banexg.AssetETF {
		t.Fatalf("markets: %+v", mars)
	}
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 30, nil)
	skipPlan(t, "daily bars", err)
	if len(ks) != 30 || ks[0].Time >= ks[29].Time || ks[29].High < ks[29].Low {
		t.Fatalf("daily bars: %d", len(ks))
	}
	since := time.Now().AddDate(-1, 0, 0).UnixMilli()
	raw, err := exg.FetchOHLCV("AAPL.US", "1d", since, 0, nil)
	skipPlan(t, "daily bars since", err)
	pre, err := exg.FetchOHLCV("AAPL.US", "1d", since, 0, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre})
	skipPlan(t, "adjusted bars", err)
	if len(raw) < 200 || len(pre) != len(raw) || pre[len(pre)-1].Close != raw[len(raw)-1].Close || pre[0].Close > raw[0].Close {
		t.Fatalf("adjust: %d %d", len(raw), len(pre))
	}
	mins, err := exg.FetchOHLCV("AAPL.US", "5m", 0, 50, nil)
	skipPlan(t, "5m bars", err)
	if len(mins) != 50 || mins[0].Time >= mins[49].Time {
		t.Fatalf("5m bars: %d", len(mins))
	}
}

func TestLive_Snapshot(t *testing.T) {
	exg := liveExchange(t)
	tk, err := exg.FetchTicker("AAPL.US", nil)
	skipPlan(t, "snapshot", err)
	if tk.Last <= 0 || tk.PreviousClose <= 0 {
		t.Fatalf("ticker: %+v", tk)
	}
	if bk, err := exg.FetchOrderBook("AAPL.US", 1, nil); err != nil {
		skipPlan(t, "last quote", err)
	} else if bk.Bids.Price[0] <= 0 || bk.Asks.Price[0] < bk.Bids.Price[0] {
		t.Fatalf("book: %+v", bk)
	}
}

func TestLive_Reference(t *testing.T) {
	exg := liveExchange(t)
	acts, err := exg.FetchCorpActions("AAPL.US", time.Now().AddDate(-5, 0, 0).UnixMilli(), 0, nil)
	skipPlan(t, "corporate actions", err)
	if len(acts) < 10 {
		t.Fatalf("actions: %d", len(acts))
	}
	days, err := exg.FetchCalendar("XNAS", 0, 0, nil)
	skipPlan(t, "calendar", err)
	if len(days) < 40 || len(days[0].Sessions) < 3 {
		t.Fatalf("calendar: %d", len(days))
	}
	rs, err := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "annual", 0, 3, nil)
	skipPlan(t, "financials", err)
	if len(rs) != 3 || rs[0].EndTime >= rs[2].EndTime || rs[2].Items["revenue"] <= 0 {
		t.Fatalf("financials: %+v", rs)
	}
}

func TestLive_WsTrades(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	out, err := exg.WatchTrades([]string{"AAPL.US"}, map[string]interface{}{banexg.ParamFeed: FeedDelayed})
	skipPlan(t, "trades stream", err)
	select {
	case tr := <-out:
		if tr.Symbol != "AAPL.US" || tr.Price <= 0 {
			t.Fatalf("trade: %+v", tr)
		}
	case <-time.After(30 * time.Second):
		t.Skip("no trade within 30s (market closed or plan without the trades stream)")
	}
}
