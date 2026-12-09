package ig

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /workingorders/otc": func(r *recorded) reply { return ok(`{"dealReference":"R1"}`) },
		"GET /confirms/":          confirmRoute(t, "confirm_working.json"),
	}, nil)
	for _, c := range []struct {
		typ    string
		params map[string]interface{}
	}{
		{"market", map[string]interface{}{banexg.ParamTriggerPrice: 1.05}},
		{"limit", map[string]interface{}{banexg.ParamTriggerPrice: 1.05}},
		{"market", map[string]interface{}{"stopDistance": 0.002}},
		{"market", map[string]interface{}{banexg.ParamPositionId: "DIAAAAA1"}},
		{"market", map[string]interface{}{banexg.ParamPositionId: "DIAAAAA1", banexg.ParamReduceOnly: true, banexg.ParamStopLossPrice: 1.0}},
	} {
		if _, err := exg.CreateOrder("EUR/USD", c.typ, "buy", 1, 1.06, c.params); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	if n := len(st.find("POST", "/positions/otc")) + len(st.find("POST", "/workingorders/otc")); n != 0 {
		t.Fatalf("rejected orders sent: %d", n)
	}
	if _, err := exg.CreateOrder("EUR/USD", "stop_market", "buy", 1, 1.09, map[string]interface{}{banexg.ParamTriggerPrice: 1.05}); err != nil {
		t.Fatal(err)
	}
	if b := jsonBody(t, st.last(t, "POST", "/workingorders/otc")); b["type"] != "STOP" || b["level"] != 1.05 {
		t.Fatalf("triggerPrice wins over price: %v", b)
	}
	if _, err := exg.EditOrder("EUR/USD", "DIAAAAW1", "", 0, 0, map[string]interface{}{banexg.ParamTriggerPrice: 1.05}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("trigger on a limit order: %v", err)
	}
}
