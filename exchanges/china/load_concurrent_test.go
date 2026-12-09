package china

import (
	"sync"
	"testing"

	"github.com/banbox/banexg"
)

// Instances created together must not read the contract table while another one is still filling it.
func TestConcurrentFirstLoad(t *testing.T) {
	lockMars.Lock()
	bases, ctMarkets, ctExgs = map[string]*ItemMarket{}, map[string]*ItemMarket{}, map[string]*Exchange{}
	lockMars.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
			if err != nil {
				t.Error(err)
				return
			}
			if mar, err := exg.MapMarket("ag2102", 2021); err != nil || mar.Symbol != "AG2102" {
				t.Errorf("ag2102: %v %v", mar, err)
			}
		}()
	}
	wg.Wait()
}
