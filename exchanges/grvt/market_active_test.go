package grvt

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newStub(t, false)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"BTC/USDT:USDT", "ETH/USDT:USDT"} {
		if m := markets[sym]; m == nil || !m.Active {
			t.Fatalf("%s (status ACTIVE) must be Active: %+v", sym, m)
		}
	}
	// OLD_USDT_Perp is REDUCE_ONLY in the fixture: positions can be closed, so it is Active with status close_only
	if m := markets["OLD/USDT:USDT"]; m == nil || !m.Active || m.Status != "close_only" {
		t.Fatalf("REDUCE_ONLY OLD/USDT:USDT must be Active with status close_only: %+v", m)
	}
}
