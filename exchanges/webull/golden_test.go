package webull

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// TestGoldenRequests pins the signed requests on the wire; timestamp, nonce and signature are checked and masked.
func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodGetAccounts, nil},
		{MethodGetSnapshots, map[string]interface{}{"category": "US_STOCK", "symbols": "AAPL,BRK B"}},
		{MethodPostOrder, map[string]interface{}{"account_id": "1", "new_orders": []interface{}{map[string]interface{}{"symbol": "AAPL", "quantity": "1"}}, banexg.ParamAccount: "default"}},
		{MethodCancelOrder, map[string]interface{}{"account_id": "1", "client_order_id": "c"}},
		{MethodPostBars, map[string]interface{}{"symbols": []string{"AAPL"}, "count": 2, "start_time": int64(1700000000000)}},
	}
	var got []string
	for _, c := range cases {
		api := *exg.Apis[c.method]
		api.Url = exg.GetHost(api.Host) + "/" + api.Path
		req := exg.Sign(&api, utils.SafeParams(c.params))
		if req.Error != nil {
			t.Fatalf("%s: %v", c.method, req.Error)
		}
		u, _ := url.Parse(req.Url)
		var query map[string]string
		if u.RawQuery != "" {
			query = map[string]string{}
			for k, v := range u.Query() {
				query[k] = v[0]
			}
		}
		var body []byte
		if req.Body != "" {
			body = []byte(req.Body)
		}
		ts, nonce := req.Headers.Get("x-timestamp"), req.Headers.Get("x-signature-nonce")
		if _, err_ := time.Parse("2006-01-02T15:04:05Z", ts); err_ != nil || len(nonce) != 32 ||
			req.Headers.Get("x-signature") != signature("sec", u.Path, u.Host, "key", ts, nonce, query, body) {
			t.Fatalf("%s: bad signature", c.method)
		}
		req.Headers.Set("x-signature", "ok")
		req.Headers.Set("x-timestamp", "ts")
		req.Headers.Set("x-signature-nonce", "n")
		var head []string
		for k, v := range req.Headers {
			head = append(head, k+"="+strings.Join(v, ","))
		}
		slices.Sort(head)
		got = append(got, fmt.Sprintf("%s %s [%s] %s private=%v risky=%v", req.Method, req.Url, strings.Join(head, " "), req.Body, req.Private, api.Risky))
	}
	want := []string{
		`GET https://api.webull.com/trading/accounts/list [X-Access-Token=tok X-App-Key=key X-Signature-Algorithm=HMAC-SHA256 X-Signature-Nonce=n X-Signature-Version=1.0 X-Signature=ok X-Timestamp=ts X-Version=v3]  private=true risky=false`,
		`GET https://api.webull.com/market-data/stocks/snapshots/list?category=US_STOCK&symbols=AAPL%2CBRK+B [X-Access-Token=tok X-App-Key=key X-Signature-Algorithm=HMAC-SHA256 X-Signature-Nonce=n X-Signature-Version=1.0 X-Signature=ok X-Timestamp=ts X-Version=v3]  private=true risky=false`,
		`POST https://api.webull.com/trading/orders/place [Content-Type=application/json X-Access-Token=tok X-App-Key=key X-Signature-Algorithm=HMAC-SHA256 X-Signature-Nonce=n X-Signature-Version=1.0 X-Signature=ok X-Timestamp=ts X-Version=v3] {"account_id":"1","new_orders":[{"quantity":"1","symbol":"AAPL"}]} private=true risky=true`,
		`POST https://api.webull.com/trading/orders/cancel [Content-Type=application/json X-Access-Token=tok X-App-Key=key X-Signature-Algorithm=HMAC-SHA256 X-Signature-Nonce=n X-Signature-Version=1.0 X-Signature=ok X-Timestamp=ts X-Version=v3] {"account_id":"1","client_order_id":"c"} private=true risky=true`,
		`POST https://api.webull.com/market-data/stocks/bars/list [Content-Type=application/json X-Access-Token=tok X-App-Key=key X-Signature-Algorithm=HMAC-SHA256 X-Signature-Nonce=n X-Signature-Version=1.0 X-Signature=ok X-Timestamp=ts X-Version=v3] {"count":2,"start_time":1700000000000,"symbols":["AAPL"]} private=true risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
