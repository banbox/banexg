package hyperliquid

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	f := newFake(t)
	f.info["meta"] = fixture(t, "meta.json")
	f.info["spotMeta"] = fixture(t, "spotMeta.json")
	exg := newTestExg(t, f, map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketLinear, banexg.MarketSpot}})
	// reload through the public path instead of the preloaded fixture catalog
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"BTC/USDC:USDC", "ETH/USDC:USDC", "kPEPE/USDC:USDC"} {
		if m := markets[sym]; m == nil || !m.Active {
			t.Fatalf("%s must be Active: %+v", sym, m)
		}
	}
	// MATIC and HPOS carry isDelisted=true in meta.json
	for _, sym := range []string{"MATIC/USDC:USDC", "HPOS/USDC:USDC"} {
		if m := markets[sym]; m == nil || m.Active {
			t.Fatalf("delisted %s must not be Active: %+v", sym, m)
		}
	}
	spot := 0
	for _, m := range markets {
		if m.Spot {
			spot++
			if !m.Active {
				t.Errorf("spot %s must be Active", m.Symbol)
			}
		}
	}
	if spot == 0 {
		t.Fatal("spot markets not loaded")
	}
}
