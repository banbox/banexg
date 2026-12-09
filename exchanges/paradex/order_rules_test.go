package paradex

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, _ := newStub(t)
	if _, err := exg.CreateOrder("ETH/USD:USDC", banexg.OdTypeLimit, banexg.OdSideSell, 0.5, 1000, map[string]interface{}{
		banexg.ParamTriggerPrice: 900.0, banexg.ParamTakeProfitPrice: 1100.0}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("two triggers: %v", err)
	}
}
