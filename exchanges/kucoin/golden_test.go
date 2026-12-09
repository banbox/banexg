package kucoin

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// goldenWire renders a signed request with the JSON body kept byte for byte when signed over it.
func goldenWire(t *testing.T, exg *KuCoin, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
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
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptPassword: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	exg.WsDecoder = gob.NewDecoder(bytes.NewReader(nil)) // replay mode freezes the clock
	exg.WsReplayTo = 1700000000000
	defer func() { exg.WsDecoder = nil }()
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodSpotGetBook, map[string]interface{}{"size": 20, "symbol": "BTC-USDT"}},
		{MethodSpotBullet, nil},
		{MethodSpotBulletPriv, nil},
		{MethodSpotGetFills, map[string]interface{}{"symbol": "BTC-USDT", "limit": 10, banexg.ParamAccount: "default"}},
		{MethodFutGetOrder, map[string]interface{}{"orderId": "a b"}},
		{MethodSpotDelOrder, map[string]interface{}{"orderId": "9", "symbol": "BTC-USDT"}},
		{MethodFutPostMargin, map[string]interface{}{"symbol": "XBTUSDTM"}},
	}
	var got []string
	for _, c := range cases {
		got = append(got, goldenWire(t, exg, c.method, utils.SafeParams(c.params)))
	}
	want := []string{
		`GET https://api.kucoin.com/api/v1/market/orderbook/level2_20?symbol=BTC-USDT [Accept=application/json]  private=false`,
		`POST https://api.kucoin.com/api/v1/bullet-public [Accept=application/json Content-Type=application/json]  private=false`,
		`POST https://api.kucoin.com/api/v1/bullet-private [Accept=application/json Content-Type=application/json Kc-Api-Key-Version=2 Kc-Api-Key=key Kc-Api-Passphrase=ahEnjI3EvS3PsW/SMYSY1PNMZFdTy9hHPGSTqldEyOY= Kc-Api-Sign=vOLZkxNxLJrhR0afNfrsSMbYyHIf9Q7KZCaEygUXX7U= Kc-Api-Timestamp=1700000000000]  private=true`,
		`GET https://api.kucoin.com/api/v1/hf/fills?limit=10&symbol=BTC-USDT [Accept=application/json Kc-Api-Key-Version=2 Kc-Api-Key=key Kc-Api-Passphrase=ahEnjI3EvS3PsW/SMYSY1PNMZFdTy9hHPGSTqldEyOY= Kc-Api-Sign=UlNVhM04yoPdcXcjms+PKtkIb4jfccoRilpWEgRupGQ= Kc-Api-Timestamp=1700000000000]  private=true`,
		`GET https://api-futures.kucoin.com/api/v1/orders/a%20b [Accept=application/json Kc-Api-Key-Version=2 Kc-Api-Key=key Kc-Api-Passphrase=ahEnjI3EvS3PsW/SMYSY1PNMZFdTy9hHPGSTqldEyOY= Kc-Api-Sign=rNmxVFCXXM7lygsV1Gik24oCi9mWvleHhE9IpD8rvrw= Kc-Api-Timestamp=1700000000000]  private=true`,
		`DELETE https://api.kucoin.com/api/v1/hf/orders/9?symbol=BTC-USDT [Accept=application/json Kc-Api-Key-Version=2 Kc-Api-Key=key Kc-Api-Passphrase=ahEnjI3EvS3PsW/SMYSY1PNMZFdTy9hHPGSTqldEyOY= Kc-Api-Sign=boDBl+OUEQCNkUoyverZz4DoCydcfOLpwnbF5AzUl80= Kc-Api-Timestamp=1700000000000]  private=true`,
		`POST https://api-futures.kucoin.com/api/v2/position/changeMarginMode [Accept=application/json Content-Type=application/json Kc-Api-Key-Version=2 Kc-Api-Key=key Kc-Api-Passphrase=ahEnjI3EvS3PsW/SMYSY1PNMZFdTy9hHPGSTqldEyOY= Kc-Api-Sign=pq9ZI7cVy3GxzbA24Yf9QOjnlIcyVie8SnamUPxb1JQ= Kc-Api-Timestamp=1700000000000] {"symbol":"XBTUSDTM"} private=true`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
