package tradovate

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"
)

// fixtureClock pins "now" to a date before the expiries of the recorded contracts (ES2612 expires 2026-12-18).
func fixtureClock() int64 { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli() }

// The products of the fixture are ReadyToTrade, so a contract is Active exactly until its expiry passes.
func TestMarketsActiveStatus(t *testing.T) {
	exg := newExg(t, newFake(t), nil)
	exg.Clock = fixtureClock
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	now := fixtureClock()
	for _, sym := range []string{"ES2612", "ES2703", "CL2701"} {
		m, ok := markets[sym]
		if !ok || m.Expiry == 0 {
			t.Fatalf("%s missing or without expiry: %+v", sym, m)
		}
		if want := m.Expiry > now; m.Active != want {
			t.Errorf("%s: Active=%v, expiry %s", sym, m.Active, m.ExpiryDatetime)
		}
	}
}
