package ctrader

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	mars, err := newExg(t, newFake(t), nil).LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, mars)
	// fixture symbols: 1 EURUSD and 2 XAUUSD are enabled, 3 EURUSD.r has enabled=false
	want := map[string]bool{"1": true, "2": true, "3": false}
	for _, m := range mars {
		if act, ok := want[m.ID]; ok {
			if m.Active != act {
				t.Errorf("symbol %s (%s): Active=%v, want %v", m.ID, m.Symbol, m.Active, act)
			}
			delete(want, m.ID)
		}
	}
	for id := range want {
		t.Errorf("symbol id %s not loaded", id)
	}
}
