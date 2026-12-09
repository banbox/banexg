package paradex

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// goldenWire renders a signed request exactly as it would be sent.
func goldenWire(t *testing.T, e *banexg.Exchange, method string, params map[string]interface{}) string {
	t.Helper()
	api := *e.Apis[method]
	api.Url = e.GetHost(api.Host) + "/" + api.Path
	req := e.Sign(&api, params)
	if req.Error != nil {
		return method + " error " + fmt.Sprint(req.Error.Code)
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	acc := ""
	if req.Private {
		acc = " acc=" + req.AccName
	}
	return fmt.Sprintf("%s %s [%s] %s private=%v%s", req.Method, req.Url, strings.Join(head, " "), req.Body, req.Private, acc)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiSecret: "0x1", banexg.OptUID: "0x2"})
	if err != nil {
		t.Fatal(err)
	}
	exg.accts.Store("default", &acct{name: "default"})
	exg.tokens.Store("default", &token{jwt: "tok", expire: time.Now().Add(time.Hour)})

	var got []string
	for _, c := range []struct {
		method string
		params map[string]interface{}
	}{
		{MethodMarkets, nil},
		{MethodBook, map[string]interface{}{"market": "BTC-USD-PERP", "depth": 20}},
		{MethodOpenOrders, map[string]interface{}{"market": "BTC-USD-PERP"}},
		{MethodGetByCid, map[string]interface{}{"client_id": "a b", banexg.ParamAccount: "default"}},
		{MethodCreateOrder, map[string]interface{}{"market": "BTC-USD-PERP", "side": "BUY", "size": "1", "flags": []string{"REDUCE_ONLY"}, "signature_timestamp": int64(1700000000000), "client_id": "<&>"}},
		{MethodModifyOrder, map[string]interface{}{"order_id": "12", "id": "12", "price": "2"}},
		{MethodCancelOrder, map[string]interface{}{"order_id": "9"}},
	} {
		got = append(got, goldenWire(t, exg.Exchange, c.method, c.params))
	}
	want := []string{
		`GET https://api.prod.paradex.trade/v1/markets [Accept=application/json]  private=false`,
		`GET https://api.prod.paradex.trade/v1/orderbook/BTC-USD-PERP?depth=20 [Accept=application/json]  private=false`,
		`GET https://api.prod.paradex.trade/v1/orders?market=BTC-USD-PERP [Accept=application/json Authorization=Bearer tok]  private=true acc=default`,
		`GET https://api.prod.paradex.trade/v1/orders/by_client_id/a%20b [Accept=application/json Authorization=Bearer tok]  private=true acc=default`,
		`POST https://api.prod.paradex.trade/v1/orders [Accept=application/json Authorization=Bearer tok Content-Type=application/json] {"client_id":"\u003c\u0026\u003e","flags":["REDUCE_ONLY"],"market":"BTC-USD-PERP","side":"BUY","signature_timestamp":1700000000000,"size":"1"} private=true acc=default`,
		`PUT https://api.prod.paradex.trade/v1/orders/12 [Accept=application/json Authorization=Bearer tok Content-Type=application/json] {"id":"12","price":"2"} private=true acc=default`,
		`DELETE https://api.prod.paradex.trade/v1/orders/9 [Accept=application/json Authorization=Bearer tok]  private=true acc=default`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n`%s`", strings.Join(got, "`,\n`"))
	}
}

// A main account key needs no UID: the address is looked up from the public key.
func TestMainKeyNeedsNoUID(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiSecret: "0x1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = exg.GetAccountCreds(""); err != nil {
		t.Fatal(err)
	}
}
