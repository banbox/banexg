package kucoin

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
	// the recorded catalogs only hold enableTrading=true spot symbols and status=Open contracts
	var spot, fut int
	for sym, m := range markets {
		if !m.Active {
			t.Errorf("%s: trading market must be Active", sym)
		}
		if m.Spot {
			spot++
		}
		if m.Contract {
			fut++
		}
	}
	if spot == 0 || fut == 0 {
		t.Fatalf("spot %d futures %d", spot, fut)
	}
}
