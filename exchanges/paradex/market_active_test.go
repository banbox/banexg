package paradex

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// The recorded perps are open, standard trading and unexpired: all of them are Active after LoadMarkets.
func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newStub(t)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"BTC/USD:USDC", "ETH/USD:USDC"} {
		if m, ok := markets[sym]; !ok || !m.Active {
			t.Errorf("%s should be Active", sym)
		}
	}
}
