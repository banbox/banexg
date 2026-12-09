package gate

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

// goldenWire renders a signed request: the timestamp and signature are checked against signRequest and masked,
// the JSON body is re-encoded with sorted keys.
func goldenWire(t *testing.T, exg *Gate, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	if sign := req.Headers.Get("SIGN"); sign != "" {
		u, _ := url.Parse(req.Url)
		ts, _ := strconv.ParseInt(req.Headers.Get("Timestamp"), 10, 64)
		want, _ := signRequest("sec", req.Method, u.EscapedPath(), u.RawQuery, req.Body, ts)
		if sign != want || ts < 1700000000 {
			t.Fatalf("%s: bad signature", method)
		}
		req.Headers.Set("SIGN", "ok")
		req.Headers.Set("Timestamp", "ts")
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
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodSpotGetTickers, map[string]interface{}{"currency_pair": "BTC_USDT"}},
		{MethodFutGetContract, map[string]interface{}{"settle": "usdt", "contract": "BTC_USDT"}},
		{MethodSpotGetOrders, map[string]interface{}{"currency_pair": "BTC_USDT", "status": "open", "limit": 10, banexg.ParamAccountType: "unified"}},
		{MethodSpotPostOrder, map[string]interface{}{"currency_pair": "BTC_USDT", "amount": "1", banexg.ParamAccountType: "unified", banexg.ParamAccount: "default"}},
		{MethodSpotPatchOrder, map[string]interface{}{"order_id": "12", "currency_pair": "BTC_USDT", "price": "2", banexg.ParamAccountType: "spot"}},
		{MethodFutPostLeverage, map[string]interface{}{"settle": "usdt", "contract": "BTC_USDT", "leverage": 5, "cross_leverage_limit": 0}},
		{MethodFutDelOrder, map[string]interface{}{"settle": "usdt", "order_id": "9"}},
		{MethodAccountGetDetail, nil},
		{MethodFutPostCrossMode, map[string]interface{}{"settle": "usdt"}},
	}
	var got []string
	for _, c := range cases {
		got = append(got, goldenWire(t, exg, c.method, utils.SafeParams(c.params)))
	}
	want := []string{
		`GET https://api.gateio.ws/api/v4/spot/tickers?currency_pair=BTC_USDT [Accept=application/json]  private=false`,
		`GET https://api.gateio.ws/api/v4/futures/usdt/contracts/BTC_USDT [Accept=application/json]  private=false`,
		`GET https://api.gateio.ws/api/v4/spot/orders?account=unified&currency_pair=BTC_USDT&limit=10&status=open [Accept=application/json Key=key Sign=ok Timestamp=ts]  private=true`,
		`POST https://api.gateio.ws/api/v4/spot/orders [Accept=application/json Content-Type=application/json Key=key Sign=ok Timestamp=ts] {"account":"unified","amount":"1","currency_pair":"BTC_USDT"} private=true`,
		`PATCH https://api.gateio.ws/api/v4/spot/orders/12?account=spot&currency_pair=BTC_USDT [Accept=application/json Content-Type=application/json Key=key Sign=ok Timestamp=ts] {"price":"2"} private=true`,
		`POST https://api.gateio.ws/api/v4/futures/usdt/positions/BTC_USDT/leverage?cross_leverage_limit=0&leverage=5 [Accept=application/json Key=key Sign=ok Timestamp=ts]  private=true`,
		`DELETE https://api.gateio.ws/api/v4/futures/usdt/orders/9 [Accept=application/json Key=key Sign=ok Timestamp=ts]  private=true`,
		`GET https://api.gateio.ws/api/v4/account/detail [Accept=application/json Key=key Sign=ok Timestamp=ts]  private=true`,
		`POST https://api.gateio.ws/api/v4/futures/usdt/positions/cross_mode [Accept=application/json Key=key Sign=ok Timestamp=ts]  private=true`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
