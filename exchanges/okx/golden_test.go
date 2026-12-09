package okx

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// goldenWire renders a signed request: the timestamp and signature are verified over the raw bytes and masked; the
// JSON body is re-encoded with sorted keys (the map encoder does not order them).
func goldenWire(t *testing.T, exg *OKX, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	if sign := req.Headers.Get("OK-ACCESS-SIGN"); sign != "" {
		ts := req.Headers.Get("OK-ACCESS-TIMESTAMP")
		_, path, _ := strings.Cut(req.Url, ".com")
		want, _ := utils.Signature(ts+req.Method+path+req.Body, "sec", "hmac", "sha256", "base64")
		at, err := time.Parse("2006-01-02T15:04:05.000Z", ts)
		if sign != want || err != nil || time.Since(at).Abs() > time.Minute {
			t.Fatalf("%s: bad signature or timestamp %s", method, ts)
		}
		req.Headers.Set("OK-ACCESS-SIGN", "ok")
		req.Headers.Set("OK-ACCESS-TIMESTAMP", "ts")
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
	return fmt.Sprintf("%s %s %s [%s] %s private=%v risky=%v", req.AccName, req.Method, req.Url,
		strings.Join(head, " "), body, req.Private, api.Risky)
}

func TestGoldenRequests(t *testing.T) {
	opts := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptPassword: "pw", banexg.OptProxy: "no"}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	type p = map[string]interface{}
	cases := []struct {
		method string
		params p
	}{
		{MethodMarketGetTicker, p{"instId": "BTC-USDT"}},
		{MethodPublicGetInstruments, nil},
		{MethodAccountGetBalance, nil},
		{MethodTradeGetOrder, p{"instId": "BTC-USDT", "clOrdId": "a b", banexg.ParamAccount: "default"}},
		{MethodAccountSetLeverage, p{"lever": 5, "instId": "BTC-USDT-SWAP", "mgnMode": "cross"}},
		{MethodTradePostOrder, p{"instId": "BTC-USDT", "sz": "1", "reduceOnly": true}},
		{MethodTradePostCancelAlgos, p{"instId": "BTC-USDT", "algoId": "9"}},
		{MethodTradePostAmendAlgos, nil},
	}
	var got []string
	for _, c := range cases {
		got = append(got, goldenWire(t, exg, c.method, utils.SafeParams(c.params)))
	}
	opts[banexg.OptEnv] = "test"
	demo, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, goldenWire(t, demo, MethodPublicGetInstruments, p{}), goldenWire(t, demo, MethodAccountGetConfig, p{}))
	want := []string{
		`default GET https://www.okx.com/api/v5/market/ticker?instId=BTC-USDT []  private=false risky=false`,
		`default GET https://www.okx.com/api/v5/public/instruments []  private=false risky=false`,
		`default GET https://www.okx.com/api/v5/account/balance [Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts]  private=true risky=false`,
		`default GET https://www.okx.com/api/v5/trade/order?clOrdId=a+b&instId=BTC-USDT [Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts]  private=true risky=false`,
		`default POST https://www.okx.com/api/v5/account/set-leverage [Content-Type=application/json Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts] {"instId":"BTC-USDT-SWAP","lever":5,"mgnMode":"cross"} private=true risky=true`,
		`default POST https://www.okx.com/api/v5/trade/order [Content-Type=application/json Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts] {"instId":"BTC-USDT","reduceOnly":true,"sz":"1"} private=true risky=true`,
		`default POST https://www.okx.com/api/v5/trade/cancel-algos [Content-Type=application/json Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts] [{"algoId":"9","instId":"BTC-USDT"}] private=true risky=true`,
		`default POST https://www.okx.com/api/v5/trade/amend-algos [Content-Type=application/json Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts]  private=true risky=true`,
		`default GET https://www.okx.com/api/v5/public/instruments [X-Simulated-Trading=1]  private=false risky=false`,
		`default GET https://www.okx.com/api/v5/account/config [Ok-Access-Key=key Ok-Access-Passphrase=pw Ok-Access-Sign=ok Ok-Access-Timestamp=ts X-Simulated-Trading=1]  private=true risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
