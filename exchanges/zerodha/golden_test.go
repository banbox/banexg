package zerodha

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// TestGoldenRequests pins the signed requests on the wire.
func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		method string
		params map[string]interface{}
	}{
		{MethodSession, map[string]interface{}{"api_key": "key", "request_token": "r", "checksum": "c"}},
		{MethodInstruments, map[string]interface{}{"exchange": "NSE"}},
		{MethodQuote, map[string]interface{}{"i": []string{"NSE:INFY", "NSE:M&M"}}},
		{MethodHistorical, map[string]interface{}{"token": uint32(5), "interval": "day", "from": "2024-01-01 00:00:00"}},
		{MethodPlaceOrder, map[string]interface{}{"variety": "regular", "quantity": "1", "autoslice": "true", banexg.ParamAccount: "default"}},
		{MethodModifyOrder, map[string]interface{}{"variety": "regular", "order_id": "9", "price": "2"}},
		{MethodCancelOrder, map[string]interface{}{"variety": "co", "order_id": "9", "parent_order_id": "8"}},
		{MethodMargins, nil},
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
		got = append(got, fmt.Sprintf("%s %s [%s] %s private=%v risky=%v", req.Method, req.Url, strings.Join(head, " "), req.Body, req.Private, api.Risky))
	}
	want := []string{
		`POST https://api.kite.trade/session/token [Content-Type=application/x-www-form-urlencoded X-Kite-Version=3] api_key=key&checksum=c&request_token=r private=false risky=false`,
		`GET https://api.kite.trade/instruments/NSE [X-Kite-Version=3]  private=false risky=false`,
		`GET https://api.kite.trade/quote?i=NSE%3AINFY&i=NSE%3AM%26M [Authorization=token key:tok X-Kite-Version=3]  private=true risky=false`,
		`GET https://api.kite.trade/instruments/historical/5/day?from=2024-01-01+00%3A00%3A00 [Authorization=token key:tok X-Kite-Version=3]  private=true risky=false`,
		`POST https://api.kite.trade/orders/regular [Authorization=token key:tok Content-Type=application/x-www-form-urlencoded X-Kite-Version=3] autoslice=true&quantity=1 private=true risky=true`,
		`PUT https://api.kite.trade/orders/regular/9 [Authorization=token key:tok Content-Type=application/x-www-form-urlencoded X-Kite-Version=3] price=2 private=true risky=true`,
		`DELETE https://api.kite.trade/orders/co/9?parent_order_id=8 [Authorization=token key:tok X-Kite-Version=3]  private=true risky=true`,
		`GET https://api.kite.trade/user/margins [Authorization=token key:tok X-Kite-Version=3]  private=true risky=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
