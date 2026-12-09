package saxo

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	for _, c := range []struct {
		typ    string
		params map[string]interface{}
		code   int
	}{
		{"take_profit_limit", map[string]interface{}{banexg.ParamTriggerPrice: 250.0}, errs.CodeNotSupport},
		{"market", map[string]interface{}{banexg.ParamTriggerPrice: 200.0}, errs.CodeParamInvalid},
		{"limit", map[string]interface{}{banexg.ParamStopLossPrice: 200.0}, errs.CodeParamInvalid},
		{"limit", map[string]interface{}{banexg.ParamTrailingDistance: 1.0}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("AAPL.US", c.typ, "sell", 10, 230, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	if _, err := exg.EditOrder("AAPL.US", "74993782", "buy", 0, 0, map[string]interface{}{banexg.ParamTriggerPrice: 200.0}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("trigger on a limit order: %v", err)
	}
	if n := st.count("POST", "/openapi/trade/v2/orders") + st.count("PATCH", "/openapi/trade/v2/orders"); n != 0 {
		t.Fatalf("rejected orders sent: %d", n)
	}
}
