package banexg

import (
	"testing"
	"time"
)

// Bar opens observed on the venues' public endpoints with the old and the current code (2026-12).
func TestKlineRevisionsTellStaleBarsApart(t *testing.T) {
	at := func(day, hour int) int64 { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC).UnixMilli() }
	cases := []struct {
		venue, market, tf string
		old, now          int64
	}{
		{"bitget", MarketSpot, "6h", at(23, 22), at(24, 0)},
		{"bitget", MarketLinear, "12h", at(23, 16), at(24, 0)},
		{"bitget", MarketLinear, "1w", at(20, 16), at(21, 0)},
		{"htx", MarketInverse, "1d", at(23, 16), at(24, 0)},
		{"deribit", MarketLinear, "3h", at(23, 23), at(24, 0)},
		{"deribit", MarketSpot, "6h", at(23, 20), at(24, 0)},
		{"deribit", MarketOption, "1d", at(23, 8), at(24, 0)},
		{"bingx", MarketSpot, "1M", at(31, 16), at(1, 0)},
	}
	for _, c := range cases {
		var hit bool
		for _, r := range KlineRevisions(c.venue) {
			hit = hit || r.Affects(c.market, c.tf, "")
		}
		if !hit || !MisalignedKline(c.tf, c.old) || MisalignedKline(c.tf, c.now) {
			t.Errorf("%s %s %s: listed %v old %v now %v", c.venue, c.market, c.tf, hit,
				MisalignedKline(c.tf, c.old), MisalignedKline(c.tf, c.now))
		}
	}
	for _, r := range KlineRevisions("htx") {
		if r.Affects(MarketSpot, "4h", "") {
			t.Error("htx 4h did not change")
		}
	}
	if len(KlineRevisions("binance")) != 0 {
		t.Error("binance has no revision")
	}
	if got := KlineRevisions("dydx"); len(got) != 3 || !got[0].Affects(MarketLinear, "5m", PriceTypeMark) {
		t.Errorf("dydx price series: %+v", got)
	}
}
