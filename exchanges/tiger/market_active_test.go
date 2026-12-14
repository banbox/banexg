package tiger

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Stocks of the recorded symbol lists are Active; an index is a reference series that is not tradable.
func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"AAPL.US", "0700.HK"} {
		if m, ok := markets[sym]; !ok || !m.Active {
			t.Errorf("%s should be Active", sym)
		}
	}
	if m, ok := markets[".DJI.US"]; !ok || m.Active {
		t.Errorf(".DJI.US index must not be Active: %+v", m)
	}
}
