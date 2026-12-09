package aster

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/exchanges/binance"
)

// Aster has no algoOrder endpoint: STOP/TAKE_PROFIT/TRAILING types are created, queried and canceled on /order.
func TestTriggerOrdersUseRegularEndpoints(t *testing.T) {
	type call struct{ method, path string }
	var calls []call
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		calls = append(calls, call{r.Method, r.URL.Path})
		form = r.Form
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"orderId":7,"symbol":"BTCUSDT","clientOrderId":"c1","status":"NEW","type":"STOP_MARKET","side":"SELL","origQty":"0.01","executedQty":"0","price":"0","avgPrice":"0","cumQuote":"0","stopPrice":"90000","time":1,"updateTime":1}`))
	}))
	defer srv.Close()
	exg := newTestExg(t, map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	exg.HttpClient = srv.Client()
	exg.EnableRateLimit = banexg.BoolFalse
	exg.Hosts.Prod[binance.HostFApiPrivate] = srv.URL + "/fapi/v3"
	exg.Markets = banexg.MarketMap{"BTC/USDT:USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT:USDT", Type: banexg.MarketLinear,
		Linear: true, Swap: true, Contract: true, Settle: "USDT", Info: banexg.InfoOf(map[string]interface{}{"orderTypes": []string{"LIMIT", "MARKET", "STOP", "STOP_MARKET", "TAKE_PROFIT", "TAKE_PROFIT_MARKET", "TRAILING_STOP_MARKET"}}), Precision: &banexg.Precision{Amount: 0.001, Price: 0.1, ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize}}}
	const sym = "BTC/USDT:USDT"
	od, err := exg.CreateOrder(sym, banexg.OdTypeStopMarket, banexg.OdSideSell, 0.01, 0, map[string]interface{}{
		banexg.ParamTriggerPrice: 90000.0, banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if calls[0] != (call{"POST", "/fapi/v3/order"}) || form.Get("type") != "STOP_MARKET" || form.Get("stopPrice") != "90000" ||
		form.Get("triggerPrice") != "" || form.Get("algoType") != "" || od.ID != "7" {
		t.Fatalf("create: %+v %v order=%+v", calls, form, od)
	}
	if _, err = exg.CancelOrder("7", sym, nil); err != nil {
		t.Fatal(err)
	}
	if calls[1] != (call{"DELETE", "/fapi/v3/order"}) || form.Get("orderId") != "7" {
		t.Fatalf("cancel: %+v %v", calls, form)
	}
	if _, err = exg.FetchOrder(sym, "7", nil); err != nil {
		t.Fatal(err)
	}
	if calls[2] != (call{"GET", "/fapi/v3/order"}) {
		t.Fatalf("fetch: %+v", calls)
	}
}
