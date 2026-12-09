package ustreasury

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit the public Treasury endpoints (no keys). Run with BANEXG_LIVE=1.
// The FRED test additionally needs FRED_API_KEY.
func liveExchange(t *testing.T, opts map[string]interface{}) *USTreasury {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return exg
}

func TestLive_YieldCurves(t *testing.T) {
	exg := liveExchange(t, nil)
	for _, curve := range []string{CurvePar, CurveReal} {
		items, err := exg.FetchYieldCurves(curve, 0, 5, nil)
		if err != nil || len(items) != 5 {
			t.Fatalf("%s latest: %v len=%d", curve, err, len(items))
		}
		last := items[len(items)-1]
		t.Logf("%s latest %s %v", curve, time.UnixMilli(last.Time).UTC().Format("2006-01-02"), last.Yields)
		if items[0].Time >= last.Time || last.Yields["10Y"] <= 0 || last.Yields["10Y"] > 0.2 {
			t.Fatalf("bad %s curves", curve)
		}
	}
	since := time.Date(2024, 12, 30, 0, 0, 0, 0, time.UTC).UnixMilli() // spans a year boundary
	items, err := exg.FetchYieldCurves(CurvePar, since, 4, nil)
	if err != nil || len(items) != 4 || items[0].Time != since {
		t.Fatalf("since: %v %+v", err, items)
	}
	if items[2].Time < time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("did not cross the year boundary")
	}
	// the real curve starts in 2003; earlier years answer 404 and must read as empty
	early := time.Date(2002, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	if real, err := exg.FetchYieldCurves(CurveReal, early, 2, nil); err != nil || len(real) != 2 || time.UnixMilli(real[0].Time).UTC().Year() != 2003 {
		t.Fatalf("real since 2002: %v %v", err, real)
	}
	t.Logf("since 2024-12-30 -> %d curves, first %v", len(items), items[0].Yields)
}

func TestLive_Securities(t *testing.T) {
	exg := liveExchange(t, nil)
	mars, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatalf("load markets: %v", err)
	}
	t.Logf("markets: %d", len(mars))
	if len(mars) < 100 {
		t.Fatalf("too few markets")
	}
	var sym string
	for s, m := range mars {
		if m.Asset != "bond" || m.Quote != "USD" || m.Expiry < exg.MilliSeconds()-86400000 {
			t.Fatalf("bad market %+v", m)
		}
		if m.Active && m.Info.Map()["security_type"] == "Bond" && m.Info.Map()["int_rate"] != "null" {
			sym = s
		}
	}
	info, err := exg.FetchBondInfo(sym, nil)
	if err != nil {
		t.Fatalf("bond info: %v", err)
	}
	t.Logf("bond %s isin=%s coupon=%v freq=%d issue=%s maturity=%s", sym, info.ISIN, info.Coupon, info.CouponFreq,
		fmtDay(info.IssueTime), fmtDay(info.Maturity))
	if info.Coupon <= 0 || info.CouponFreq != 2 || info.Maturity <= info.IssueTime {
		t.Fatalf("bad info %+v", info)
	}
	if byIsin, err := exg.FetchBondInfo(info.ISIN, nil); err != nil || byIsin.CUSIP != sym {
		t.Fatalf("lookup by isin: %v", err)
	}
	if _, err = exg.FetchBondInfo("000000000", nil); err == nil {
		t.Fatalf("unknown cusip must fail")
	}
}

func TestLive_Fred(t *testing.T) {
	key := os.Getenv("FRED_API_KEY")
	if key == "" {
		t.Skip("set FRED_API_KEY to run the FRED live test")
	}
	exg := liveExchange(t, map[string]interface{}{"ApiKey": key})
	ks, err := exg.FetchOHLCV("DGS10", "1d", 0, 10, nil)
	if err != nil || len(ks) == 0 || ks[0].Time >= ks[len(ks)-1].Time {
		t.Fatalf("DGS10: %v %v", err, ks)
	}
	t.Logf("DGS10 last %s %v", fmtDay(ks[len(ks)-1].Time), ks[len(ks)-1].Close)
}

// TestLive_FredNoKey: with no key the FRED call fails clearly while Treasury sources keep working.
func TestLive_FredNoKey(t *testing.T) {
	exg := liveExchange(t, nil)
	if _, err := exg.FetchOHLCV("DGS10", "1d", 0, 5, nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("want CredsRequired, got %v", err)
	}
	if items, err := exg.FetchYieldCurves(CurvePar, 0, 1, nil); err != nil || len(items) != 1 {
		t.Fatalf("treasury must still work: %v", err)
	}
}
