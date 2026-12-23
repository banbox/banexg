package binance

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
)

// FetchOrder with only a client order id sends that id alone: an empty orderId next to origClientOrderId is
// never put on the wire, in any market type.
func TestFetchOrderByClientIDRequestShape(t *testing.T) {
	var path string
	var query url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"orderId":42,"symbol":"BTCUSDT","clientOrderId":"cid-1","status":"FILLED","type":"LIMIT","side":"BUY","executedQty":"1","origQty":"1","price":"100","avgPrice":"100","cumQuote":"100","time":100,"updateTime":200}`))
	}))
	defer srv.Close()
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	exg.HttpClient = srv.Client()
	exg.EnableRateLimit = banexg.BoolFalse
	for h, prefix := range map[string]string{HostPrivate: "/api/v3", HostFApiPrivate: "/fapi/v1", HostDApiPrivate: "/dapi/v1",
		HostSApi: "/sapi/v1", HostEApiPrivate: "/eapi/v1"} {
		exg.Hosts.Prod[h] = srv.URL + prefix
	}
	exg.Markets = banexg.MarketMap{
		"BTC/USDT":         {ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true},
		"BTC/USDT:USDT":    {ID: "BTCUSDT", Symbol: "BTC/USDT:USDT", Type: banexg.MarketLinear, Linear: true, Swap: true, Settle: "USDT"},
		"BTC/USD:BTC":      {ID: "BTCUSD_PERP", Symbol: "BTC/USD:BTC", Type: banexg.MarketInverse, Inverse: true, Swap: true, Settle: "BTC"},
		"BTC/USDT-margin":  {ID: "BTCUSDT", Symbol: "BTC/USDT-margin", Type: banexg.MarketMargin, Margin: true},
		"BTC-1-100-C/USDT": {ID: "BTC-261225-100000-C", Symbol: "BTC-1-100-C/USDT", Type: banexg.MarketOption, Option: true},
	}
	cases := []struct {
		name, symbol, orderID string
		params                map[string]interface{}
		path, idKey           string
		wantOrderID           string
	}{
		{"spot cid", "BTC/USDT", "", map[string]interface{}{banexg.ParamClientOrderId: "cid-1"}, "/api/v3/order", "origClientOrderId", ""},
		{"linear cid", "BTC/USDT:USDT", "", map[string]interface{}{banexg.ParamClientOrderId: "cid-1"}, "/fapi/v1/order", "origClientOrderId", ""},
		{"inverse cid", "BTC/USD:BTC", "", map[string]interface{}{banexg.ParamClientOrderId: "cid-1"}, "/dapi/v1/order", "origClientOrderId", ""},
		{"margin cid", "BTC/USDT-margin", "", map[string]interface{}{banexg.ParamClientOrderId: "cid-1", banexg.ParamMarginMode: "isolated"}, "/sapi/v1/margin/order", "origClientOrderId", ""},
		{"option cid", "BTC-1-100-C/USDT", "", map[string]interface{}{banexg.ParamClientOrderId: "cid-1"}, "/eapi/v1/order", "clientOrderId", ""},
		{"spot id only", "BTC/USDT", "42", nil, "/api/v3/order", "", "42"},
		{"linear id and cid", "BTC/USDT:USDT", "42", map[string]interface{}{banexg.ParamClientOrderId: "cid-1"}, "/fapi/v1/order", "origClientOrderId", "42"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, query = "", nil
			// the response of the stub does not fit every market type's order shape; only the request matters here
			_, _ = exg.FetchOrder(c.symbol, c.orderID, c.params)
			if path != c.path {
				t.Fatalf("path %q, want %q", path, c.path)
			}
			if c.idKey != "" && query.Get(c.idKey) != "cid-1" {
				t.Fatalf("%s=%q, want cid-1 (query %v)", c.idKey, query.Get(c.idKey), query)
			}
			if c.wantOrderID == "" && query.Has("orderId") {
				t.Fatalf("orderId must not be sent with a client id only: %v", query)
			}
			if c.wantOrderID != "" && query.Get("orderId") != c.wantOrderID {
				t.Fatalf("orderId=%q, want %q", query.Get("orderId"), c.wantOrderID)
			}
		})
	}
	for _, p := range []map[string]interface{}{nil, {banexg.ParamAlgoOrder: true}} {
		path = ""
		if _, err := exg.FetchOrder("BTC/USDT:USDT", "", p); err == nil || path != "" {
			t.Fatalf("no id at all must fail before any request, got err=%v path=%q", err, path)
		}
	}
}
