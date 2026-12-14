package webull

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// The recorded dumps list trading instruments (status OC) and one not tradable (status NT): only the latter is inactive.
func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"AAPL.US", "SPY.US", "0700.HK"} {
		if m, ok := markets[sym]; !ok || !m.Active {
			t.Errorf("%s should be Active", sym)
		}
	}
	if m, ok := markets["ZZZZ.US"]; !ok || m.Active {
		t.Errorf("ZZZZ.US (status NT) must not be Active: %+v", m)
	}
}
