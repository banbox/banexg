package zerodha

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	s := stubServer(t, map[string]handler{"POST /orders/co": fixed(200, `{"status":"success","data":{"order_id":"1"}}`)}, nil)
	for _, params := range []map[string]interface{}{{banexg.ParamTriggerPrice: 1490.0}, {banexg.ParamSlippage: 0.01}} {
		if _, err := s.exg.CreateOrder("INFY.NS", "limit", "buy", 1, 1500, params); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%v: %v", params, err)
		}
	}
	if _, err := s.exg.CreateOrder("INFY.NS", "limit", "buy", 1, 1500, map[string]interface{}{banexg.ParamTriggerPrice: 1490.0, ParamVariety: "co"}); err != nil {
		t.Fatal(err)
	}
	if f := s.last(t, "POST", "/orders/co").form(); f.Get("trigger_price") != "1490" || f.Get("order_type") != "LIMIT" {
		t.Fatalf("cover order: %v", f)
	}
}
