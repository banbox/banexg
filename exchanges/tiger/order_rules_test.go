package tiger

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	stp := `{"code":0,"data":{"items":[{"id":9,"orderId":1,"symbol":"AAPL","action":"SELL","orderType":"STP","totalQuantity":10,"auxPrice":100,"timeInForce":"DAY"}]}}`
	exg, reqs := stubServer(t, map[string]handler{MethodOrders: fixed(200, stp), MethodModifyOrder: fixed(200, `{"code":0,"data":{"id":9}}`)}, nil)
	for _, typ := range []string{"market", "limit", "trailing_stop_market"} {
		_, err := exg.CreateOrder("AAPL.US", typ, "sell", 1, 100, map[string]interface{}{banexg.ParamTriggerPrice: 90.0})
		if err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%s with trigger: %v", typ, err)
		}
	}
	if _, err := exg.EditOrder("AAPL.US", "9", "sell", 0, 95, map[string]interface{}{banexg.ParamTriggerPrice: 90.0}); err != nil {
		t.Fatal(err)
	}
	if b := last(reqs).Biz; b["aux_price"] != 90.0 || b["limit_price"] != nil {
		t.Fatalf("triggerPrice must be the new stop: %v", b)
	}
}
