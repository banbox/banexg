package tradovate

import (
	"testing"
	"time"
)

// The products of the fixture are ReadyToTrade, so a contract is Active exactly until its expiry passes.
func TestMarketsActiveStatus(t *testing.T) {
	exg := newExg(t, newFake(t), nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	// no AssertMarketActive: the fixture's expiries are fixed dates, after which no contract is Active
	now := time.Now().UnixMilli()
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
