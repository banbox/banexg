package oanda

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"strings"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	exg, st := newStub(t, banexgtest.Routes{"POST " + accP + "/orders": {201, fixture(t, "order_limit_pending.json")}})
	for _, c := range []struct {
		typ    string
		params map[string]interface{}
		code   int
	}{
		{"market", map[string]interface{}{banexg.ParamTriggerPrice: 1.05}, errs.CodeParamInvalid},
		{"limit", map[string]interface{}{banexg.ParamTriggerPrice: 1.05}, errs.CodeParamInvalid},
		{"market", map[string]interface{}{banexg.ParamPositionId: "7"}, errs.CodeNotSupport},
		{"take_profit_market", map[string]interface{}{banexg.ParamPositionId: "7", banexg.ParamStopLossPrice: 1.0}, errs.CodeParamInvalid},
		{"trailing_stop_market", map[string]interface{}{banexg.ParamPositionId: "7", banexg.ParamTrailingDistance: 0.01,
			banexg.ParamTriggerPrice: 1.05}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("EUR/USD", c.typ, "sell", 100, 1.06, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	for typ, native := range map[string]string{"stop_market": `"type":"STOP"`, "take_profit_market": `"type":"TAKE_PROFIT"`} {
		params := map[string]interface{}{banexg.ParamTriggerPrice: 1.05}
		if typ == "take_profit_market" {
			params[banexg.ParamPositionId] = "7"
		}
		if _, err := exg.CreateOrder("EUR/USD", typ, "sell", 100, 1.09, params); err != nil {
			t.Fatal(err)
		}
		if b := st.last(t, "POST", accP+"/orders").Body; !strings.Contains(b, native) || !strings.Contains(b, `"price":"1.05"`) {
			t.Fatalf("%s: %s", typ, b)
		}
	}
}
