package coinbase

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _, _ := stubServer(t, nil)
	banexgtest.AssertMarketActive(t, exg.Markets)
	// both recorded products are online, not disabled and not restricted
	for _, sym := range []string{"BTC/USD", "ETH/USDC"} {
		if m := exg.Markets[sym]; m == nil || !m.Active {
			t.Errorf("%s should be active: %+v", sym, m)
		}
	}
}
