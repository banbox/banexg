package kraken

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newMockExchange(t, baseReplies)
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	// the recorded catalogs only hold online pairs and tradeable, not suspended, not expired instruments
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
