package backpack

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil)
	banexgtest.AssertMarketActive(t, exg.Markets)
	// the fixture holds only Open order books, so every loaded market must be Active
	for sym, m := range exg.Markets {
		if !m.Active {
			t.Errorf("%s: Open order book but not Active", sym)
		}
	}
}
