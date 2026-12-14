package edgex

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newStub(t)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	// the recorded metadata only holds tradable contracts (enableTrade=true), so all of them are Active
	for sym, m := range markets {
		if !m.Active {
			t.Errorf("%s: enableTrade contract must be Active", sym)
		}
	}
	if m := markets[sym]; m == nil || !m.Active {
		t.Fatalf("%s must be Active: %+v", sym, m)
	}
}
