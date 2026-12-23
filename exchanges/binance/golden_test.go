package binance

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

var goldenTS = regexp.MustCompile(`timestamp=\d{13}`)

// goldenWire renders a signed request: the signature is checked against signBinance and masked, as is the timestamp.
func goldenWire(t *testing.T, exg *Binance, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	url, body := req.Url, req.Body
	for _, text := range []*string{&url, &body} {
		payload, sig, ok := strings.Cut(*text, "&signature=")
		if !ok {
			continue
		}
		if i := strings.Index(payload, "?"); i >= 0 {
			payload = payload[i+1:]
		}
		if want, _ := signBinance("sec", payload); sig != want {
			t.Fatalf("%s: bad signature", method)
		}
		*text = goldenTS.ReplaceAllString(strings.TrimSuffix(*text, sig)+"ok", "timestamp=ts")
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	return fmt.Sprintf("%s %s %s %s [%s] %s private=%v risky=%v", method, req.AccName, req.Method, url,
		strings.Join(head, " "), body, req.Private, api.Risky)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	type p = map[string]interface{}
	cases := []struct {
		method string
		params p
	}{
		{MethodPublicGetDepth, p{"symbol": "BTCUSDT", "limit": 5, banexg.ParamSettleCoins: []string{"USDT"}}},
		{MethodPublicGetTime, nil},
		{MethodSapiGetSystemStatus, nil},
		{MethodSapiGetAccountApiRestrictions, nil},
		{MethodPrivateGetAccount, p{"omitZeroBalances": true}},
		{MethodPrivatePostOrder, p{"symbol": "BTCUSDT", "newClientOrderId": "a b/c", "quantity": 0.5, banexg.ParamAccount: "default"}},
		{MethodFapiPrivatePostOrder, p{"symbol": "BTCUSDT", "reduceOnly": true}},
		{MethodFapiPrivatePutOrder, p{"orderId": 12}},
		{MethodFapiPrivateDeleteOrder, p{"orderId": "7", "symbol": "BTCUSDT"}},
		{MethodFapiPrivateDeleteBatchOrders, p{"symbol": "BTCUSDT", ParamOrderIds: []string{"1", "2"}}},
		{MethodPublicPostUserDataStream, nil},
		{MethodPublicPutUserDataStream, p{"listenKey": "abc"}},
		{MethodFapiPrivatePostListenKey, nil},
		{MethodFapiPrivateDeleteListenKey, p{"listenKey": "abc"}},
		{MethodSapiPostUserListenToken, p{"symbol": "BTCUSDT"}},
	}
	var got []string
	for _, c := range cases {
		got = append(got, goldenWire(t, exg, c.method, utils.SafeParams(c.params)))
	}
	want := []string{
		`publicGetDepth default GET https://api.binance.com/api/v3/depth?limit=5&symbol=BTCUSDT []  private=false risky=false`,
		`publicGetTime default GET https://api.binance.com/api/v3/time []  private=false risky=false`,
		`sapiGetSystemStatus default GET https://api.binance.com/sapi/v1/system/status []  private=false risky=false`,
		`sapiGetAccountApiRestrictions default GET https://api.binance.com/sapi/v1/account/apiRestrictions?recvWindow=30000&timestamp=ts&signature=ok [X-Mbx-Apikey=key]  private=true risky=false`,
		`privateGetAccount default GET https://api.binance.com/api/v3/account?omitZeroBalances=true&recvWindow=30000&timestamp=ts&signature=ok [X-Mbx-Apikey=key]  private=true risky=false`,
		`privatePostOrder default POST https://api.binance.com/api/v3/order [Content-Type=application/x-www-form-urlencoded X-Mbx-Apikey=key] newClientOrderId=a+b%2Fc&quantity=0.5&recvWindow=30000&symbol=BTCUSDT&timestamp=ts&signature=ok private=true risky=true`,
		`fapiPrivatePostOrder default POST https://fapi.binance.com/fapi/v1/order [Content-Type=application/x-www-form-urlencoded X-Mbx-Apikey=key] recvWindow=30000&reduceOnly=true&symbol=BTCUSDT&timestamp=ts&signature=ok private=true risky=true`,
		`fapiPrivatePutOrder default PUT https://fapi.binance.com/fapi/v1/order [Content-Type=application/x-www-form-urlencoded X-Mbx-Apikey=key] orderId=12&recvWindow=30000&timestamp=ts&signature=ok private=true risky=true`,
		`fapiPrivateDeleteOrder default DELETE https://fapi.binance.com/fapi/v1/order?orderId=7&recvWindow=30000&symbol=BTCUSDT&timestamp=ts&signature=ok [X-Mbx-Apikey=key]  private=true risky=true`,
		`fapiPrivateDeleteBatchOrders default DELETE https://fapi.binance.com/fapi/v1/batchOrders?orderIdList=%5B1+2%5D&recvWindow=30000&symbol=BTCUSDT&timestamp=ts&orderidlist=%5B1%2C2%5D&signature=ok [X-Mbx-Apikey=key]  private=true risky=true`,
		`publicPostUserDataStream default POST https://api.binance.com/api/v3/userDataStream []  private=false risky=false`,
		`publicPutUserDataStream default PUT https://api.binance.com/api/v3/userDataStream?listenKey=abc []  private=false risky=false`,
		`fapiPrivatePostListenKey default POST https://fapi.binance.com/fapi/v1/listenKey [Content-Type=application/x-www-form-urlencoded X-Mbx-Apikey=key]  private=true risky=false`,
		`fapiPrivateDeleteListenKey default DELETE https://fapi.binance.com/fapi/v1/listenKey [Content-Type=application/x-www-form-urlencoded X-Mbx-Apikey=key] listenKey=abc private=true risky=false`,
		`sapiPostUserListenToken default POST https://api.binance.com/sapi/v1/userListenToken [Content-Type=application/x-www-form-urlencoded X-Mbx-Apikey=key] recvWindow=30000&symbol=BTCUSDT&timestamp=ts&signature=ok private=true risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
