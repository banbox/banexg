package aster

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/exchanges/binance"
)

// FetchOrder with only a client order id sends origClientOrderId alone, never an empty orderId (futures and spot).
func TestFetchOrderByClientIDRequestShape(t *testing.T) {
	var path string
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		path, form = r.URL.Path, r.Form
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"orderId":7,"symbol":"BTCUSDT","clientOrderId":"c1","status":"FILLED","type":"LIMIT","side":"BUY","origQty":"1","executedQty":"1","price":"1","avgPrice":"1","cumQuote":"1","time":1,"updateTime":1}`))
	}))
	defer srv.Close()
	exg := newTestExg(t, nil)
	exg.HttpClient = srv.Client()
	exg.EnableRateLimit = banexg.BoolFalse
	exg.Hosts.Prod[binance.HostFApiPrivate] = srv.URL + "/fapi/v3"
	exg.Hosts.Prod[binance.HostPrivate] = srv.URL + "/api/v3"
	exg.Markets = banexg.MarketMap{
		"BTC/USDT:USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT:USDT", Type: banexg.MarketLinear, Linear: true, Swap: true, Contract: true, Settle: "USDT"},
		"BTC/USDT":      {ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true},
	}
	for _, c := range []struct{ symbol, path string }{{"BTC/USDT:USDT", "/fapi/v3/order"}, {"BTC/USDT", "/api/v3/order"}} {
		path, form = "", nil
		od, err := exg.FetchOrder(c.symbol, "", map[string]interface{}{banexg.ParamClientOrderId: "c1"})
		if err != nil {
			t.Fatalf("%s: %v", c.symbol, err)
		}
		if path != c.path || form.Get("origClientOrderId") != "c1" || form.Has("orderId") {
			t.Fatalf("%s: path %q form %v", c.symbol, path, form)
		}
		if od.ID != "7" {
			t.Fatalf("%s: order %+v", c.symbol, od)
		}
	}
}
