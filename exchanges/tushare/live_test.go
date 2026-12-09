package tushare

import (
	"os"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests need a Tushare token with at least 2000 points in TUSHARE_TOKEN (every interface needs it),
// and BANEXG_LIVE=1. Run: BANEXG_LIVE=1 TUSHARE_TOKEN=... go test ./tushare/ -run Live -v
func liveExchange(t *testing.T) *Tushare {
	t.Helper()
	token := os.Getenv("TUSHARE_TOKEN")
	banexgtest.LiveOnly(t, "TUSHARE_TOKEN")
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptApiKey: token})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

func TestLive_Data(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.GetMarket("600519.SH")
	if err != nil || m.ExgReal != "XSHG" || m.Precision.Amount != 100 {
		t.Fatalf("market: %v %+v", err, m)
	}
	raw, err := exg.FetchOHLCV("600519.SH", "1d", 0, 30, nil)
	if err != nil || len(raw) != 30 || raw[0].Time >= raw[29].Time || raw[29].Volume < 1000 {
		t.Fatalf("daily: %v %d", err, len(raw))
	}
	pre, err := exg.FetchOHLCV("600519.SH", "1d", 0, 30, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre})
	if err != nil || pre[29].Close != raw[29].Close {
		t.Fatalf("pre-adjusted last close must equal raw: %v", err)
	}
	days, err := exg.FetchCalendar("XSHG", 0, 0, nil)
	if err != nil || len(days) < 200 {
		t.Fatalf("calendar: %v %d", err, len(days))
	}
	acts, err := exg.FetchCorpActions("600519.SH", 0, 0, nil)
	if err != nil || len(acts) == 0 {
		t.Fatalf("corp actions: %v %d", err, len(acts))
	}
	reps, err := exg.FetchFinReports("600519.SH", banexg.FinIncome, "annual", 0, 3, nil)
	if err != nil || len(reps) != 3 || reps[0].PubTime <= reps[0].EndTime {
		t.Fatalf("income: %v %d", err, len(reps))
	}
	if _, err = exg.FetchFinReports("600519.SH", banexg.FinValuation, "", 0, 3, nil); err != nil {
		t.Fatalf("valuation: %v", err)
	}
	t.Logf("%s bars=%d days=%d actions=%d reports=%d", m.Symbol, len(raw), len(days), len(acts), len(reps))
}

// Minute bars need the separate "A股历史分钟" permission; a permission error skips the test.
func TestLive_Minutes(t *testing.T) {
	exg := liveExchange(t)
	ks, err := exg.FetchOHLCV("600519.SH", "5m", 0, 48, nil)
	if err != nil && err.Code == errs.CodeForbidden {
		t.Skipf("no minute permission: %v", err)
	}
	if err != nil || len(ks) != 48 {
		t.Fatalf("5m: %v %d", err, len(ks))
	}
}
