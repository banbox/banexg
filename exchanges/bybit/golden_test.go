package bybit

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
func goldenWire(t *testing.T, exg *Bybit, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		return method + " error " + req.Error.Message()
	}
	if sign := req.Headers.Get("X-Bapi-Sign"); sign != "" {
		u, _ := url.Parse(req.Url)
		ts := req.Headers.Get("X-Bapi-Timestamp")
		payload := ts + "key" + req.Headers.Get("X-Bapi-Recv-Window") + u.RawQuery + req.Body
		want, _ := utils.Signature(payload, "sec", "hmac", "sha256", "hex")
		if n, _ := strconv.ParseInt(ts, 10, 64); sign != want || n < 1700000000000 {
			t.Fatalf("%s: bad signature", method)
		}
		req.Headers.Set("X-Bapi-Sign", "ok")
		req.Headers.Set("X-Bapi-Timestamp", "ts")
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
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{
		goldenWire(t, exg, MethodPublicGetV5MarketTickers, map[string]interface{}{"category": "spot", "symbol": "BTCUSDT"}),
		goldenWire(t, exg, MethodPublicGetV5MarketTime, map[string]interface{}{}),
		goldenWire(t, exg, MethodPrivateGetV5OrderRealtime, map[string]interface{}{"category": "linear", "orderLinkId": "a b+/", banexg.ParamAccount: "default"}),
		goldenWire(t, exg, MethodPrivateGetV5AccountInfo, map[string]interface{}{}),
		goldenWire(t, exg, MethodPrivatePostV5OrderCreate, map[string]interface{}{"symbol": "BTCUSDT", "qty": "1", banexg.ParamBrokerId: "brk"}),
		goldenWire(t, exg, MethodPrivatePostV5AccountUpgradeToUta, map[string]interface{}{}),
		goldenWire(t, exg, MethodPrivatePostOptionUsdcOpenapiPrivateV1PlaceOrder, map[string]interface{}{"symbol": "x"}),
		goldenWire(t, exg, MethodPrivateGetSpotV3PrivateAccount, map[string]interface{}{}),
	}
	want := []string{
		`GET https://api.bybit.com/v5/market/tickers?category=spot&symbol=BTCUSDT []  private=false`,
		`GET https://api.bybit.com/v5/market/time []  private=false`,
		`GET https://api.bybit.com/v5/order/realtime?category=linear&orderLinkId=a+b%2B%2F [X-Bapi-Api-Key=key X-Bapi-Recv-Window=30000 X-Bapi-Sign=ok X-Bapi-Timestamp=ts]  private=true`,
		`GET https://api.bybit.com/v5/account/info [X-Bapi-Api-Key=key X-Bapi-Recv-Window=30000 X-Bapi-Sign=ok X-Bapi-Timestamp=ts]  private=true`,
		`POST https://api.bybit.com/v5/order/create [Content-Type=application/json Referer=brk X-Bapi-Api-Key=key X-Bapi-Recv-Window=30000 X-Bapi-Sign=ok X-Bapi-Timestamp=ts] {"brokerId":"brk","qty":"1","symbol":"BTCUSDT"} private=true`,
		`POST https://api.bybit.com/v5/account/upgrade-to-uta [Content-Type=application/json X-Bapi-Api-Key=key X-Bapi-Recv-Window=30000 X-Bapi-Sign=ok X-Bapi-Timestamp=ts] {} private=true`,
		`POST https://api.bybit.com/option/usdc/openapi/private/v1/place-order [Content-Type=application/json X-Bapi-Api-Key=key X-Bapi-Sign=ok X-Bapi-Timestamp=ts] {"symbol":"x"} private=true`,
		`privateGetSpotV3PrivateAccount error unsupported api`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
