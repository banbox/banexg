package kis

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	s := stubServer(t, nil, nil)
	params := func(dvsn string) map[string]interface{} {
		res := map[string]interface{}{banexg.ParamTriggerPrice: 70000.0}
		if dvsn != "" {
			res[ParamOrdDvsn] = dvsn
		}
		return res
	}
	for _, typ := range []string{"limit", "market"} {
		if err := orderErr(s, typ, 1, 71000, params("")); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if n := len(s.requests("/order-cash")); n != 0 {
		t.Fatalf("rejected orders sent: %d", n)
	}
	if err := orderErr(s, "limit", 1, 71000, params("22")); err != nil {
		t.Fatal(err)
	}
	if f := s.form("/order-cash"); f["ORD_DVSN"] != "22" || f["CNDT_PRIC"] != "70000" {
		t.Fatalf("%v", f)
	}
}
