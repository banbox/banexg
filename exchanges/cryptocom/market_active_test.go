package cryptocom

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg := newExgFor(t, newFakeServer(t))
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, mars)
	// every recorded instrument has tradable=true, so every loaded market must be Active
	for sym, m := range mars {
		if !m.Active {
			t.Errorf("%s: tradable instrument but not Active", sym)
		}
	}
}
