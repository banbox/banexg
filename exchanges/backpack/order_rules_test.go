package backpack

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	if _, err := exg.CreateOrder("SOL/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideSell, 1, 150, map[string]interface{}{
		banexg.ParamTriggerPrice: 140.0, banexg.ParamTakeProfitPrice: 170.0}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("two triggers: %v", err)
	}
	for _, r := range *reqs {
		if r.Method == "POST" {
			t.Fatalf("nothing may be sent: %v", r)
		}
	}
}
