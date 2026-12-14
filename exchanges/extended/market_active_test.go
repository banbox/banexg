package extended

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newStub(t, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	// the recorded markets are all active=true/status=ACTIVE
	for sym, m := range markets {
		if !m.Active {
			t.Errorf("%s: ACTIVE market must be Active", sym)
		}
	}
	if m := markets["BTC/USD:USD"]; m == nil || !m.Active {
		t.Fatalf("BTC/USD:USD must be Active: %+v", m)
	}
}
