package dydx

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg := newTestExg(t, newFakeNode(t), nil)
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, mars)
	for _, sym := range []string{"BTC/USDC:USDC", "ETH/USDC:USDC", "DOGE/USDC:USDC"} {
		if m := mars[sym]; m == nil || !m.Active {
			t.Errorf("%s (ACTIVE) should be Active: %+v", sym, m)
		}
	}
	// FINAL_SETTLEMENT markets are dropped from the catalog, never listed as tradable
	if m := mars["MATIC/USDC:USDC"]; m != nil {
		t.Errorf("FINAL_SETTLEMENT market must not be listed: %+v", m)
	}
}
