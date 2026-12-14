package pacifica

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// The venue lists only tradable markets: every one is Active after LoadMarkets.
func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newTestExg(t, newFake(t), map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear}})
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"BTC/USDC:USDC", "SOL/USDC"} {
		if m, ok := markets[sym]; !ok || !m.Active {
			t.Errorf("%s should be Active", sym)
		}
	}
}
