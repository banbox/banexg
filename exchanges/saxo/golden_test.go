package saxo

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// TestGoldenRequests pins the authenticated requests on the wire.
func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodBalance, map[string]interface{}{"AccountKey": "A==", "ClientKey": "C==", "$top": 2}},
		{MethodPlaceOrder, map[string]interface{}{"Uic": 211, "Amount": 1.5, ParamRequestID: "r1", banexg.ParamAccount: "default"}},
		{MethodPatchOrder, map[string]interface{}{"OrderId": "9"}},
		{MethodCancelOrder, map[string]interface{}{"OrderIds": "9", "AccountKey": "A==", ParamRequestID: "r2"}},
		{MethodReauth, map[string]interface{}{"contextid": "c1"}},
		{MethodSchedule, map[string]interface{}{"Uic": 211, "AssetType": "Stock"}},
	}
	var got []string
	for _, c := range cases {
		api := *exg.Apis[c.method]
		api.Url = exg.GetHost(api.Host) + "/" + api.Path
		req := exg.Sign(&api, utils.SafeParams(c.params))
		if req.Error != nil {
			t.Fatalf("%s: %v", c.method, req.Error)
		}
		var head []string
		for k, v := range req.Headers {
			head = append(head, k+"="+strings.Join(v, ","))
		}
		slices.Sort(head)
		body := req.Body
		if body != "" {
			var v interface{}
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(v)
			body = string(data)
		}
		got = append(got, fmt.Sprintf("%s %s [%s] %s private=%v risky=%v", req.Method, req.Url, strings.Join(head, " "), body, req.Private, api.Risky))
	}
	want := []string{
		`GET https://gateway.saxobank.com/openapi/port/v1/balances?%24top=2&AccountKey=A%3D%3D&ClientKey=C%3D%3D [Authorization=Bearer tok]  private=true risky=false`,
		`POST https://gateway.saxobank.com/openapi/trade/v2/orders [Authorization=Bearer tok Content-Type=application/json X-Request-Id=r1] {"Amount":1.5,"Uic":211} private=true risky=true`,
		`PATCH https://gateway.saxobank.com/openapi/trade/v2/orders [Authorization=Bearer tok Content-Type=application/json] {"OrderId":"9"} private=true risky=true`,
		`DELETE https://gateway.saxobank.com/openapi/trade/v2/orders/9?AccountKey=A%3D%3D [Authorization=Bearer tok X-Request-Id=r2]  private=true risky=true`,
		`PUT https://live-streaming.saxobank.com/oapi/streaming/ws/authorize?contextid=c1 [Authorization=Bearer tok]  private=true risky=false`,
		`GET https://gateway.saxobank.com/openapi/ref/v1/instruments/tradingschedule/211/Stock [Authorization=Bearer tok]  private=true risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
