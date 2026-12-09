package aster

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/exchanges/binance"
)

// Aster spot names trigger orders the futures way (STOP, STOP_MARKET ...), unlike binance spot.
func TestSpotTriggerOrderTypes(t *testing.T) {
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.Form
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"orderId":7,"symbol":"BTCUSDT","status":"NEW","type":"STOP","side":"SELL"}`))
	}))
	defer srv.Close()
	exg := newTestExg(t, map[string]interface{}{banexg.OptMarketType: banexg.MarketSpot})
	exg.HttpClient = srv.Client()
	exg.EnableRateLimit = banexg.BoolFalse
	exg.Hosts.Prod[binance.HostPrivate] = srv.URL + "/api/v3"
	exg.Markets = banexg.MarketMap{"BTC/USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true,
		Info:      banexg.InfoOf(map[string]interface{}{"orderTypes": []string{"LIMIT", "MARKET", "STOP", "STOP_MARKET", "TAKE_PROFIT", "TAKE_PROFIT_MARKET"}}),
		Precision: &banexg.Precision{Amount: 0.001, Price: 0.1, ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize}}}
	for _, tc := range []struct {
		odType, native, price string
		in                    float64
	}{
		{banexg.OdTypeStopMarket, "STOP_MARKET", "", 0},
		{banexg.OdTypeStopLimit, "STOP", "89000", 89000},
		{banexg.OdTypeTakeProfitMarket, "TAKE_PROFIT_MARKET", "", 0},
		{banexg.OdTypeTakeProfitLimit, "TAKE_PROFIT", "91000", 91000},
	} {
		if _, err := exg.CreateOrder("BTC/USDT", tc.odType, banexg.OdSideSell, 0.01, tc.in,
			map[string]interface{}{banexg.ParamTriggerPrice: 90000.0}); err != nil {
			t.Fatalf("%s: %v", tc.odType, err)
		}
		if form.Get("type") != tc.native || form.Get("price") != tc.price || form.Get("stopPrice") != "90000" {
			t.Fatalf("%s: %v", tc.odType, form)
		}
	}
}
