package saxo

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// The recorded instruments are tradable (IsTradable true or absent): all of them are Active after LoadMarkets.
func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"EUR/USD", "AAPL.US", "0700.HK"} {
		if m, ok := markets[sym]; !ok || !m.Active {
			t.Errorf("%s should be Active", sym)
		}
	}
}
