package china

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestLoadMarketsForSymbols(t *testing.T) {
	exchange, err := New(map[string]interface{}{
		banexg.OptMarketType: banexg.MarketLinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer exchange.Close()
	var loader banexg.SymbolScopedMarketLoader = exchange
	markets, err := loader.LoadMarketsForSymbols(true, []string{"IF2409", "AG2409"})
	if err != nil {
		t.Fatal(err)
	}
	for _, symbol := range []string{"IF2409", "AG2409"} {
		if market := markets[symbol]; market == nil || market.Symbol != symbol {
			t.Fatalf("missing requested market %s", symbol)
		}
	}
}
