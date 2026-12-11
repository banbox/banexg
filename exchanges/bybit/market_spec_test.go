package bybit

import (
	"context"
	"testing"

	"github.com/banbox/banexg"
)

func TestFetchOptionMarkets_LowercaseOptionType(t *testing.T) {
	exg := mustNewBybit(t, "BybitTestOptionType")
	opt := map[string]interface{}{
		"symbol": "BTC-29MAR24-70000-C", "baseCoin": "BTC", "quoteCoin": "USD", "settleCoin": "USDC", "status": "Trading",
		"optionsType": "Call", "launchTime": "1690000000000", "deliveryTime": "1711699200000",
		"priceFilter":   map[string]interface{}{"minPrice": "5", "maxPrice": "10000000", "tickSize": "5"},
		"lotSizeFilter": map[string]interface{}{"minOrderQty": "0.01", "maxOrderQty": "200", "qtyStep": "0.01"},
	}
	setBybitTestRequest(t, func(_ context.Context, _ string, _ map[string]interface{}, _ int, _, _ bool) *banexg.HttpRes {
		return &banexg.HttpRes{Content: mustInstrumentsInfoResp(t, "option", []map[string]interface{}{opt}, "", 1700000000000)}
	})
	markets, err := exg.fetchOptionMarkets(map[string]interface{}{})
	if err != nil || len(markets) != 1 {
		t.Fatalf("%v %v", err, markets)
	}
	for _, m := range markets {
		if m.OptionType != "call" || m.Strike != 70000 {
			t.Fatalf("option %+v", m)
		}
		if m.Exercise != banexg.ExerciseEuropean || m.Rules == nil || m.Rules.Delivery != banexg.DeliveryCash {
			t.Fatalf("exercise style and delivery are data: %+v", m)
		}
	}
}

func TestContractTickerOpenInterest(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	tk := (&ContractTicker{BaseTicker: BaseTicker{Symbol: "BTCUSDT", LastPrice: "1"}, OpenInterest: "1234.5"}).ToStdTicker(exg, banexg.MarketLinear, nil)
	if tk.OpenInterest != 1234.5 {
		t.Fatalf("open interest %v", tk.OpenInterest)
	}
}
