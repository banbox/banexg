package longbridge

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesParams(t *testing.T) {
	exg := testExg(t, nil)
	us, _ := exg.Exchange.GetMarket("AAPL.US")
	for _, args := range []map[string]interface{}{
		{ParamOrderType: "LO", banexg.ParamTriggerPrice: 9.0},
		{"remark": "x"},
		{banexg.ParamActivationPrice: 9.0},
	} {
		if _, err := exg.orderBody(us, "limit", "sell", 1, 10, args); err == nil {
			t.Fatalf("%v must be rejected", args)
		}
	}
	_, err := exg.EditOrder("AAPL.US", "1", "sell", 1, 10, map[string]interface{}{"remark": "x"})
	if err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatal(err)
	}
	body, err := exg.orderBody(us, "limit", "sell", 1, 10, map[string]interface{}{ParamOrderType: "LIT", banexg.ParamTriggerPrice: 11.0})
	if err != nil || body["trigger_price"] != "11" || body["submitted_price"] != "10" {
		t.Fatalf("%v %v", body, err)
	}
}
