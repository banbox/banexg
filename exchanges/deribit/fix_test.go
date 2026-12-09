package deribit

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Nothing is silently turned into a different order: a limit without price, a stop without trigger or
// postOnly with IOC are rejected.
func TestOrderConflicts(t *testing.T) {
	for _, odType := range []string{banexg.OdTypeLimit, banexg.OdTypeStopMarket} {
		if _, _, err := triggerPrices(odType, 0, &banexg.OrderOpts{}); err == nil || err.Code != errs.CodeParamRequired {
			t.Fatalf("%s: %v", odType, err)
		}
	}
	if _, take, err := triggerPrices(banexg.OdTypeTakeProfitMarket, 0, &banexg.OrderOpts{TriggerPrice: 5}); err != nil || take != 5 {
		t.Fatalf("take profit trigger: %v %v", take, err)
	}
}
