package htx

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// goldenWire renders a signed request: the timestamp and signature are checked and masked, the JSON body is
// re-encoded with sorted keys.
func goldenWire(t *testing.T, exg *HTX, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	reqUrl := req.Url
	u, _ := url.Parse(req.Url)
	if sig := u.Query().Get("Signature"); sig != "" {
		stamp := u.Query().Get("Timestamp")
		ts, err := time.Parse("2006-01-02T15:04:05", stamp)
		var rest []string
		for _, part := range strings.Split(u.RawQuery, "&") {
			if !strings.HasPrefix(part, "Signature=") {
				rest = append(rest, part)
			}
		}
		want, _ := signQuery("sec", req.Method, u.Host, u.EscapedPath(), strings.Join(rest, "&"))
		if err != nil || sig != want || ts.Year() < 2024 {
			t.Fatalf("%s: bad signature", method)
		}
		reqUrl = strings.Replace(reqUrl, percentEncode(sig), "ok", 1)
		reqUrl = strings.Replace(reqUrl, percentEncode(stamp), "ts", 1)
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
	return fmt.Sprintf("%s %s [%s] %s private=%v", req.Method, reqUrl, strings.Join(head, " "), body, req.Private)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{
		goldenWire(t, exg, MethodSpotGetKline, map[string]interface{}{"symbol": "btcusdt", "period": "1min", "size": 5}),
		goldenWire(t, exg, MethodSpotGetTickers, map[string]interface{}{}),
		goldenWire(t, exg, MethodSpotGetBalance, map[string]interface{}{"account-id": "42", banexg.ParamAccount: "default"}),
		goldenWire(t, exg, MethodLinGetOrder, map[string]interface{}{"contract_code": "BTC-USDT", "q": "a b+/:"}),
		goldenWire(t, exg, MethodSpotPostOrder, map[string]interface{}{"symbol": "btcusdt", "amount": "1"}),
		goldenWire(t, exg, MethodSpotCancelOrder, map[string]interface{}{"order-id": "7"}),
		goldenWire(t, exg, MethodLinCancelAlgo, map[string]interface{}{paramBody: []interface{}{map[string]interface{}{"algo_id": "1"}}}),
	}
	want := []string{
		`GET https://api.huobi.pro/market/history/kline?period=1min&size=5&symbol=btcusdt [Accept=application/json User-Agent=banexg]  private=false`,
		`GET https://api.huobi.pro/market/tickers [Accept=application/json User-Agent=banexg]  private=false`,
		`GET https://api.huobi.pro/v1/account/accounts/42/balance?AccessKeyId=key&Signature=ok&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp=ts [Accept=application/json User-Agent=banexg]  private=true`,
		`GET https://api.hbdm.com/v5/trade/order?AccessKeyId=key&Signature=ok&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp=ts&contract_code=BTC-USDT&q=a%20b%2B%2F%3A [Accept=application/json User-Agent=banexg]  private=true`,
		`POST https://api.huobi.pro/v1/order/orders/place?AccessKeyId=key&Signature=ok&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp=ts [Accept=application/json Content-Type=application/json User-Agent=banexg] {"amount":"1","symbol":"btcusdt"} private=true`,
		`POST https://api.huobi.pro/v1/order/orders/7/submitCancel?AccessKeyId=key&Signature=ok&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp=ts [Accept=application/json Content-Type=application/json User-Agent=banexg] {} private=true`,
		`POST https://api.hbdm.com/v5/algo/cancel_orders?AccessKeyId=key&Signature=ok&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp=ts [Accept=application/json Content-Type=application/json User-Agent=banexg] [{"algo_id":"1"}] private=true`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
