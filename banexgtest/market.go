package banexgtest

import (
	"testing"

	"github.com/banbox/banexg"
)

// AssertMarketActive checks the Market.Active / Market.Status contract of a catalog returned by LoadMarkets (the
// path that derives Active from Status): the catalog is not empty, at least one market is Active, Status is empty or
// one of the banexg.Status* values, and a suspended or delisting market is never Active. Call it on the result of
// LoadMarkets, not of FetchMarkets, which skips the common derivation.
func AssertMarketActive(t testing.TB, markets banexg.MarketMap) {
	t.Helper()
	if len(markets) == 0 {
		t.Fatal("no markets loaded")
	}
	active := 0
	for sym, m := range markets {
		switch m.Status {
		case "", banexg.StatusCloseOnly, banexg.StatusRisk:
		case banexg.StatusSuspended, banexg.StatusDelisting:
			if m.Active {
				t.Errorf("%s: status %q but Active", sym, m.Status)
			}
		default:
			t.Errorf("%s: unknown status %q", sym, m.Status)
		}
		if m.Active {
			active++
		}
	}
	if active == 0 {
		t.Errorf("none of the %d markets is Active", len(markets))
	}
}
