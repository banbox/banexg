package htx

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestTriggerKindFollowsType(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"POST /v1/order/orders/place": `{"status":"ok","data":"1"}`,
		"POST /v5/algo/order":         `{"code":200,"data":[{"algo_id":"2"}]}`,
	})
	trig := func() map[string]interface{} { return map[string]interface{}{banexg.ParamTriggerPrice: 55000.0} }
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeTakeProfitLimit, banexg.OdSideSell, 0.001, 56000, trig()); err != nil {
		t.Fatal(err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v1/order/orders/place"), `"operator":"gte"`, `"type":"sell-stop-limit"`)
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeTakeProfitMarket, banexg.OdSideSell, 0.001, 0, trig()); err != nil {
		t.Fatal(err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v5/algo/order"), `"type":"tp"`, `"tp_trigger_price":"55000"`)
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeStopMarket, banexg.OdSideSell, 0.001, 54000, trig()); err != nil {
		t.Fatal(err)
	}
	if body := lastReq(reqs, "POST", "/v5/algo/order").Body; strings.Contains(body, `"price"`) {
		t.Fatalf("stop_market sent a limit price: %s", body)
	}
	for _, c := range []struct {
		symbol, odType string
		params         map[string]interface{}
		code           int
	}{
		{"BTC/USDT", banexg.OdTypeStopMarket, trig(), errs.CodeNotSupport}, // spot has stop-limit only
		{"BTC/USDT:USDT", banexg.OdTypeStopLimit, map[string]interface{}{banexg.ParamPostOnly: true}, errs.CodeParamRequired},
		{"BTC/USDT", banexg.OdTypeLimit, map[string]interface{}{"operator": "gte"}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder(c.symbol, c.odType, banexg.OdSideSell, 0.001, 56000, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%s %v: %v", c.odType, c.params, err)
		}
	}
}
