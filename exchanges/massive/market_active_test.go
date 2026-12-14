package massive

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, stub{
		"/v3/reference/tickers":        testdata(t, "tickers_p1.json"),
		"/v3/reference/tickers?cursor": testdata(t, "tickers_p2.json"),
	})
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"A.US", "SPY.US"} {
		if m := markets[sym]; m == nil || !m.Active {
			t.Fatalf("%s (active=true) must be Active: %+v", sym, m)
		}
	}
}
