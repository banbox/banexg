package bitget

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// goldenWire renders a signed request: the timestamp and signature are checked and masked, the JSON body is
// re-encoded with sorted keys.
func goldenWire(t *testing.T, exg *Bitget, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	if sign := req.Headers.Get("Access-Sign"); sign != "" {
		u, _ := url.Parse(req.Url)
		ts := req.Headers.Get("Access-Timestamp")
		pathQuery := u.EscapedPath()
		if u.RawQuery != "" {
			pathQuery += "?" + u.RawQuery
		}
		want, _ := utils.Signature(ts+req.Method+pathQuery+req.Body, "sec", "hmac", "sha256", "base64")
		if n, _ := strconv.ParseInt(ts, 10, 64); sign != want || n < 1700000000000 {
			t.Fatalf("%s: bad signature", method)
		}
		req.Headers.Set("Access-Sign", "ok")
		req.Headers.Set("Access-Timestamp", "ts")
	}
	body := req.Body
	if body != "" {
		var v interface{}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(v)
		body = string(data)
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	return fmt.Sprintf("%s %s [%s] %s private=%v", req.Method, req.Url, strings.Join(head, " "), body, req.Private)
}

func TestGoldenRequests(t *testing.T) {
	opts := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptPassword: "pass"}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	demo, err := New(map[string]interface{}{banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{
		goldenWire(t, exg, MethodSpotGetTickers, map[string]interface{}{"symbol": "BTCUSDT", "limit": 5}),
		goldenWire(t, exg, MethodSpotGetSymbols, map[string]interface{}{}),
		goldenWire(t, exg, MethodMixGetOrderDetail, map[string]interface{}{"symbol": "BTCUSDT", "clientOid": "a b+/", "px": 0.00001, banexg.ParamAccount: "default"}),
		goldenWire(t, exg, MethodMixPostPlaceOrder, map[string]interface{}{"symbol": "BTCUSDT", "size": "1"}),
		goldenWire(t, exg, MethodMixPostCancelOrder, map[string]interface{}{}),
		goldenWire(t, demo, MethodMixGetContracts, map[string]interface{}{"productType": "susdt-futures"}),
	}
	want := []string{
		`GET https://api.bitget.com/api/v2/spot/market/tickers?limit=5&symbol=BTCUSDT []  private=false`,
		`GET https://api.bitget.com/api/v2/spot/public/symbols []  private=false`,
		`GET https://api.bitget.com/api/v2/mix/order/detail?clientOid=a+b%2B%2F&px=0.00001&symbol=BTCUSDT [Access-Key=key Access-Passphrase=pass Access-Sign=ok Access-Timestamp=ts Locale=en-US]  private=true`,
		`POST https://api.bitget.com/api/v2/mix/order/place-order [Access-Key=key Access-Passphrase=pass Access-Sign=ok Access-Timestamp=ts Content-Type=application/json Locale=en-US] {"size":"1","symbol":"BTCUSDT"} private=true`,
		`POST https://api.bitget.com/api/v2/mix/order/cancel-order [Access-Key=key Access-Passphrase=pass Access-Sign=ok Access-Timestamp=ts Content-Type=application/json Locale=en-US]  private=true`,
		`GET https://api.bitget.com/api/v2/mix/market/contracts?productType=susdt-futures [Paptrading=1]  private=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
