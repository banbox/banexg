package alpaca

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil)
	banexgtest.AssertMarketActive(t, exg.Markets)
	if m, err := exg.GetMarket("AAPL.US"); err != nil || !m.Active {
		t.Fatalf("AAPL.US should be active: %v %+v", err, m)
	}
	if m, err := exg.GetMarket("ZZZZ.US"); err != nil || m.Active {
		t.Fatalf("ZZZZ.US (tradable=false) should be inactive: %v %+v", err, m)
	}
}
