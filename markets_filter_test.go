package banexg

import (
	"slices"
	"testing"
)

func TestFilterByMarketTypeDropsUnknownAndOtherTypes(t *testing.T) {
	e := &Exchange{}
	e.Markets = MarketMap{
		"BTC/USDT":      {Type: MarketSpot},
		"ETH/USDT":      {Type: MarketSpot, Margin: true},
		"BTC/USDT:USDT": {Type: MarketLinear},
	}
	all := []string{"BTC/USDT", "ETH/USDT", "BTC/USDT:USDT", "XBTUSDTM"}
	for marketType, want := range map[string][]string{
		"":           all[:3],
		MarketLinear: {"BTC/USDT:USDT"},
		MarketMargin: {"ETH/USDT"},
	} {
		got := FilterByMarketType(e, slices.Clone(all), marketType, func(s string) string { return s })
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v", marketType, got)
		}
	}
}
