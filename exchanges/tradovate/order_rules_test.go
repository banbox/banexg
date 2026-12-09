package tradovate

import (
	"encoding/json"
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	for _, params := range []map[string]interface{}{{banexg.ParamTriggerPrice: 5000.0}, {"text": "x"}} {
		_, err := exg.CreateOrder("ES2612", banexg.OdTypeLimit, banexg.OdSideSell, 1, 5001, params)
		if err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%v: %v", params, err)
		}
	}
	if n := len(f.requests("POST", "order/placeorder")); n != 0 {
		t.Fatalf("rejected orders sent: %d", n)
	}
	if _, err := exg.CreateOrder("ES2612", banexg.OdTypeStopMarket, banexg.OdSideSell, 1, 6000, map[string]interface{}{banexg.ParamTriggerPrice: 5000.0}); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(f.requests("POST", "order/placeorder")[0].Body), &body)
	if body["orderType"] != "Stop" || body["stopPrice"] != 5000.0 || body["price"] != nil {
		t.Fatalf("%v", body)
	}
}
