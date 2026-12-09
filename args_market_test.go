package banexg

import (
	"sync"
	"testing"
)

// GetArgsMarket resolves under the market type of args without writing the instance's MarketType/ContractType;
// concurrent callers with different market types must not disturb each other (run with -race).
func TestGetArgsMarketConcurrent(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{MarketType: MarketSpot}}
	e.AddMarkets(
		&Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Quote: "USDT", Type: MarketSpot, Spot: true, Precision: &Precision{}},
		&Market{ID: "BTCUSDT", Symbol: "BTC/USDT:USDT", Type: MarketLinear, Contract: true, Precision: &Precision{}},
	)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for n := 0; n < 200; n++ {
				typ, want, sym := MarketLinear, "BTC/USDT:USDT", "BTC/USDT"
				if i%2 == 1 {
					typ, want = MarketSpot, "BTC/USDT"
				}
				m, err := e.GetArgsMarket(sym, map[string]interface{}{ParamMarket: typ})
				if err != nil || m.Symbol != want {
					t.Errorf("type %s want %s got %v %v", typ, want, m, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	if e.MarketType != MarketSpot || e.ContractType != "" {
		t.Fatalf("instance state changed: %q %q", e.MarketType, e.ContractType)
	}
}
