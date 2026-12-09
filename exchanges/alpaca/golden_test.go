package alpaca

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// TestGoldenRequests pins the signed requests on the wire.
func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodGetAssets, map[string]interface{}{"status": "active", "asset_class": "us_equity"}},
		{MethodGetBars, map[string]interface{}{"symbol": "BRK.B", "timeframe": "1Min", "limit": 2}},
		{MethodPostOrder, map[string]interface{}{"symbol": "AAPL", "qty": "1", "extended_hours": true, banexg.ParamAccount: "default"}},
		{MethodPatchOrder, map[string]interface{}{"order_id": "a b", "qty": "2"}},
		{MethodDelOrder, map[string]interface{}{"order_id": "9"}},
		{MethodGetAccount, nil},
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
		`GET https://api.alpaca.markets/v2/assets?asset_class=us_equity&status=active [Accept=application/json Apca-Api-Key-Id=key Apca-Api-Secret-Key=sec]  private=true risky=false`,
		`GET https://data.alpaca.markets/v2/stocks/BRK.B/bars?limit=2&timeframe=1Min [Accept=application/json Apca-Api-Key-Id=key Apca-Api-Secret-Key=sec]  private=true risky=false`,
		`POST https://api.alpaca.markets/v2/orders [Accept=application/json Apca-Api-Key-Id=key Apca-Api-Secret-Key=sec Content-Type=application/json] {"extended_hours":true,"qty":"1","symbol":"AAPL"} private=true risky=true`,
		`PATCH https://api.alpaca.markets/v2/orders/a%20b [Accept=application/json Apca-Api-Key-Id=key Apca-Api-Secret-Key=sec Content-Type=application/json] {"qty":"2"} private=true risky=true`,
		`DELETE https://api.alpaca.markets/v2/orders/9 [Accept=application/json Apca-Api-Key-Id=key Apca-Api-Secret-Key=sec]  private=true risky=true`,
		`GET https://api.alpaca.markets/v2/account [Accept=application/json Apca-Api-Key-Id=key Apca-Api-Secret-Key=sec]  private=true risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
