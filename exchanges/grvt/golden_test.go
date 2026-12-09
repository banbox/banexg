package grvt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// goldenWire renders a signed request exactly as it would be sent.
func goldenWire(t *testing.T, e *banexg.Exchange, method string, params map[string]interface{}) string {
	t.Helper()
	api := *e.Apis[method]
	api.Url = e.GetHost(api.Host) + "/" + api.Path
	req := e.Sign(&api, params)
	if req.Error != nil {
		return method + " error " + fmt.Sprint(req.Error.Code)
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	acc := ""
	if req.Private {
		acc = " acc=" + req.AccName
	}
	return fmt.Sprintf("%s %s [%s] %s private=%v%s", req.Method, req.Url, strings.Join(head, " "), req.Body, req.Private, acc)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "0x1", banexg.OptUID: "42"})
	if err != nil {
		t.Fatal(err)
	}
	exg.sessions.Store("default", &session{cookie: "gravity=c", accountID: "acc", expire: time.Now().Add(time.Hour)})

	var got []string
	for _, c := range []struct {
		method string
		params map[string]interface{}
	}{
		{MethodInstruments, map[string]interface{}{"is_active": true}},
		{MethodTicker, nil},
		{MethodKline, map[string]interface{}{"instrument": "BTC_USDT_Perp", "limit": 5, "interval": "CI_1_M"}},
		{MethodGetOrder, map[string]interface{}{"order_id": "1", banexg.ParamAccount: "default"}},
		{MethodCreateOrder, map[string]interface{}{"order": map[string]interface{}{"sub_account_id": "42", "is_market": false, "legs": []interface{}{map[string]interface{}{"size": "1", "instrument": "x<y"}}}}},
		{MethodOpenOrders, map[string]interface{}{"sub_account_id": "7"}},
		{MethodPositions, nil},
	} {
		got = append(got, goldenWire(t, exg.Exchange, c.method, c.params))
	}
	want := []string{
		`POST https://market-data.grvt.io/full/v1/all_instruments [Content-Type=application/json] {"is_active":true} private=false`,
		`POST https://market-data.grvt.io/full/v1/ticker [Content-Type=application/json] {} private=false`,
		`POST https://market-data.grvt.io/full/v1/kline [Content-Type=application/json] {"instrument":"BTC_USDT_Perp","interval":"CI_1_M","limit":5} private=false`,
		`POST https://trades.grvt.io/full/v1/order [Content-Type=application/json Cookie=gravity=c X-Grvt-Account-Id=acc] {"order_id":"1","sub_account_id":"42"} private=true acc=default`,
		`POST https://trades.grvt.io/full/v1/create_order [Content-Type=application/json Cookie=gravity=c X-Grvt-Account-Id=acc] {"order":{"is_market":false,"legs":[{"instrument":"x\u003cy","size":"1"}],"sub_account_id":"42"},"sub_account_id":"42"} private=true acc=default`,
		`POST https://trades.grvt.io/full/v1/open_orders [Content-Type=application/json Cookie=gravity=c X-Grvt-Account-Id=acc] {"sub_account_id":"7"} private=true acc=default`,
		`POST https://trades.grvt.io/full/v1/positions [Content-Type=application/json Cookie=gravity=c X-Grvt-Account-Id=acc] {"sub_account_id":"42"} private=true acc=default`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n`%s`", strings.Join(got, "`,\n`"))
	}
}
