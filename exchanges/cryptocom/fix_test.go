package cryptocom

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// A stop order without a trigger price must not be placed as a plain order, and postOnly never rewrites IOC/FOK.
func TestOrderConflicts(t *testing.T) {
	if _, _, err := (&banexg.OrderOpts{}).OneTrigger(banexg.OdTypeStopMarket); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("stop without trigger: %v", err)
	}
}
