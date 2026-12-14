package gate

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	// the in-package stub catalogs only hold tradable spot pairs and "trading" contracts
	for _, sym := range []string{"BTC/USDT", "BTC/USDT:USDT", "BTC/USD:BTC"} {
		if m := markets[sym]; m == nil || !m.Active {
			t.Fatalf("%s must be Active: %+v", sym, m)
		}
	}
}
