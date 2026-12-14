package lighter

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stub(t, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	// every recorded market (perp BTC/ETH, spot ETH/USDC) has status "active"
	for _, sym := range []string{"BTC/USDC:USDC", "ETH/USDC:USDC", "ETH/USDC"} {
		if m := markets[sym]; m == nil || !m.Active {
			t.Fatalf("%s must be Active: %+v", sym, m)
		}
	}
}
