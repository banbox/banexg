package banexg

import (
	"math"
	"testing"
)

func TestAdjust(t *testing.T) {
	klines := []*Kline{
		{Time: 1, Close: 100}, {Time: 2, Close: 50}, {Time: 3, Close: 48}, {Time: 4, Close: 49},
	}
	actions := []*CorpAction{
		{Type: CorpDividend, ExTime: 3, Cash: 2}, // 50 -> 48
		{Type: CorpSplit, ExTime: 2, Ratio: 2},   // 100 -> 50
	}
	factors := AdjFactorsFromActions(klines, actions)
	if len(factors) != 2 || factors[0].Factor != 2 || math.Abs(factors[1].Factor-2*50.0/48) > 1e-12 {
		t.Fatalf("factors: %+v %+v", factors[0], factors[1])
	}
	post := ApplyAdjust(klines, factors, AdjPost)
	pre := ApplyAdjust(klines, factors, AdjPre)
	for i, want := range []float64{100, 100, 100, 49 * factors[1].Factor} {
		if math.Abs(post[i].Close-want) > 1e-9 {
			t.Errorf("post[%d]=%v want %v", i, post[i].Close, want)
		}
	}
	for i, want := range []float64{100 / factors[1].Factor, 48, 48, 49} {
		if math.Abs(pre[i].Close-want) > 1e-9 {
			t.Errorf("pre[%d]=%v want %v", i, pre[i].Close, want)
		}
	}
	if klines[0].Close != 100 || len(ApplyAdjust(klines, nil, AdjPre)) != 4 {
		t.Error("raw klines must stay untouched")
	}
}

func TestTTMReports(t *testing.T) {
	day := int64(86400000)
	rep := func(q int, period string, rev float64, pub int64) *FinReport {
		return &FinReport{EndTime: int64(q) * 91 * day, PubTime: pub, Period: period, Items: map[string]float64{"rev": rev}}
	}
	// single-quarter figures: ttm from the fourth quarter on, pub time is the latest part
	single := []*FinReport{rep(1, "quarter", 10, 1), rep(2, "quarter", 20, 2), rep(3, "quarter", 30, 3), rep(4, "quarter", 40, 4), rep(5, "quarter", 50, 5)}
	got := TTMReports(single, false)
	if len(got) != 2 || got[0].Items["rev"] != 100 || got[1].Items["rev"] != 140 || got[1].PubTime != 5 || got[1].Period != "ttm" {
		t.Fatalf("single: %+v", got)
	}
	// a missing quarter breaks the window
	if got = TTMReports([]*FinReport{single[0], single[1], single[3], single[4]}, false); len(got) != 0 {
		t.Fatalf("gap: %+v", got)
	}
	// year-to-date figures: Q1 10, H1 30, 9M 60, FY 100, Q1' 15, H1' 40
	ytd := []*FinReport{rep(1, "quarter", 10, 1), rep(2, "quarter", 30, 2), rep(3, "quarter", 60, 3), rep(4, "annual", 100, 4),
		rep(5, "quarter", 15, 5), rep(6, "quarter", 40, 6)}
	got = TTMReports(ytd, true) // quarters: 20 30 40 15 25 -> 105, 110
	if len(got) != 2 || got[0].Items["rev"] != 105 || got[1].Items["rev"] != 110 || got[0].EndTime != ytd[4].EndTime {
		t.Fatalf("ytd: %+v", got)
	}
	if ytd[1].Items["rev"] != 30 {
		t.Fatal("input must not change")
	}
}
