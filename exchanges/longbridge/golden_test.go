package longbridge

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// TestGoldenRequests pins the signed requests on the wire; the legacy signature is recomputed and masked.
func TestGoldenRequests(t *testing.T) {
	legacy := testExg(t, map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptToken: "tok"})
	oauth := testExg(t, map[string]interface{}{banexg.OptApiKey: "cid", banexg.OptToken: "Bearer us_tok"})
	cases := []struct {
		exg    *Longbridge
		method string
		params map[string]interface{}
	}{
		{legacy, MethodTradeToday, map[string]interface{}{"status": []string{"NewStatus", "WaitToNew"}, "symbol": "700.HK"}},
		{legacy, MethodTradeSubmit, map[string]interface{}{"symbol": "700.HK", "side": "Buy", banexg.ParamAccount: "default"}},
		{legacy, MethodTradeReplace, map[string]interface{}{"order_id": "1", "quantity": "2"}},
		{legacy, MethodTradeCancel, map[string]interface{}{"order_id": "1"}},
		{legacy, MethodAssetAccount, nil},
		{oauth, MethodAssetStock, map[string]interface{}{"symbol": []string{"700.HK", "AAPL.US"}}},
		{oauth, MethodOAuthToken, map[string]interface{}{"grant_type": "refresh_token", "client_id": "cid", "refresh_token": "a b"}},
	}
	var got []string
	for _, c := range cases {
		api := *c.exg.Apis[c.method]
		api.Url = c.exg.GetHost(api.Host) + "/" + api.Path
		req := c.exg.Sign(&api, utils.SafeParams(c.params))
		if req.Error != nil {
			t.Fatalf("%s: %v", c.method, req.Error)
		}
		if sign := req.Headers.Get("x-api-signature"); sign != "" {
			u, _ := url.Parse(req.Url)
			ts := req.Headers.Get("x-timestamp")
			if sign != signature("sec", req.Method, u.Path, u.RawQuery, "tok", "key", ts, []byte(req.Body)) || len(ts) != 10 {
				t.Fatalf("%s: bad signature", c.method)
			}
			req.Headers.Set("x-api-signature", "ok")
			req.Headers.Set("x-timestamp", "ts")
		}
		body := req.Body
		if strings.HasPrefix(body, "{") {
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
		got = append(got, fmt.Sprintf("%s %s [%s] %s private=%v risky=%v", req.Method, req.Url, strings.Join(head, " "), body, req.Private, api.Risky))
	}
	want := []string{
		`GET https://openapi.longbridge.com/v1/trade/order/today?status=NewStatus&status=WaitToNew&symbol=700.HK [Accept=application/json Authorization=tok X-Api-Key=key X-Api-Signature=ok X-Dc-Region=ap X-Timestamp=ts]  private=true risky=false`,
		`POST https://openapi.longbridge.com/v1/trade/order [Accept=application/json Authorization=tok Content-Type=application/json; charset=utf-8 X-Api-Key=key X-Api-Signature=ok X-Dc-Region=ap X-Timestamp=ts] {"side":"Buy","symbol":"700.HK"} private=true risky=true`,
		`PUT https://openapi.longbridge.com/v1/trade/order [Accept=application/json Authorization=tok Content-Type=application/json; charset=utf-8 X-Api-Key=key X-Api-Signature=ok X-Dc-Region=ap X-Timestamp=ts] {"order_id":"1","quantity":"2"} private=true risky=true`,
		`DELETE https://openapi.longbridge.com/v1/trade/order?order_id=1 [Accept=application/json Authorization=tok X-Api-Key=key X-Api-Signature=ok X-Dc-Region=ap X-Timestamp=ts]  private=true risky=true`,
		`GET https://openapi.longbridge.com/v1/asset/account [Accept=application/json Authorization=tok X-Api-Key=key X-Api-Signature=ok X-Dc-Region=ap X-Timestamp=ts]  private=true risky=false`,
		`GET https://openapi.longbridge.com/v1/asset/stock?symbol=700.HK&symbol=AAPL.US [Accept=application/json Authorization=Bearer us_tok X-Api-Key=cid X-Dc-Region=us]  private=true risky=false`,
		`POST https://openapi.longbridge.com/oauth2/token [Accept=application/json Content-Type=application/x-www-form-urlencoded] client_id=cid&grant_type=refresh_token&refresh_token=a+b private=false risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
