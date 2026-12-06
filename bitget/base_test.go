package bitget

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/banbox/banexg"
)

// newMockBitget builds an exchange with credentials whose given endpoints are served by handler.
func newMockBitget(t *testing.T, handler http.HandlerFunc, methods ...string) *Bitget {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	exg, err := New(map[string]interface{}{
		banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptPassword: "pass",
	})
	if err != nil {
		t.Fatalf("new bitget: %v", err)
	}
	for _, method := range methods {
		ent := exg.Apis[method]
		exg.Hosts.Prod[ent.Host] = server.URL + "/api/v2"
		exg.Hosts.Test[ent.Host] = server.URL + "/api/v2"
		ent.Url = server.URL + "/api/v2/" + ent.Path
	}
	return exg
}

func ok(data string) string {
	return `{"code":"00000","msg":"success","requestTime":1700000000000,"data":` + data + `}`
}

// seedMarkets registers the usual spot + linear + inverse test markets (same id for spot and linear).
func seedMarkets(exg *Bitget) {
	exg.Markets = banexg.MarketMap{}
	exg.MarketsById = banexg.MarketArrMap{}
	prec := func(price, amount float64, mode int) *banexg.Precision {
		return &banexg.Precision{Price: price, ModePrice: mode, Amount: amount, ModeAmount: mode}
	}
	for _, m := range []*banexg.Market{
		{ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true, Base: "BTC", Quote: "USDT",
			Precision: prec(2, 6, banexg.PrecModeDecimalPlace), Info: map[string]interface{}{"productType": ""}},
		{ID: "BTCUSDT", Symbol: "BTC/USDT:USDT", Type: banexg.MarketLinear, Swap: true, Contract: true, Linear: true,
			Base: "BTC", Quote: "USDT", Settle: "USDT", SettleID: "USDT", ContractSize: 1,
			Precision: prec(0.1, 0.001, banexg.PrecModeTickSize), Info: map[string]interface{}{"productType": ProdUsdtFutures}},
		{ID: "BTCUSD", Symbol: "BTC/USD:BTC", Type: banexg.MarketInverse, Swap: true, Contract: true, Inverse: true,
			Base: "BTC", Quote: "USD", Settle: "BTC", SettleID: "BTC", ContractSize: 1,
			Precision: prec(0.5, 1, banexg.PrecModeTickSize), Info: map[string]interface{}{"productType": ProdCoinFutures}},
	} {
		m.Limits = &banexg.MarketLimits{}
		exg.Markets[m.Symbol] = m
		exg.MarketsById[m.ID] = append(exg.MarketsById[m.ID], m)
	}
}
