package cryptocom

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg := newExgFor(t, newFakeServer(t))
	for _, params := range []map[string]interface{}{
		{banexg.ParamTakeProfitPrice: 45000.0},
		{banexg.ParamTriggerPrice: 45000.0, banexg.ParamPostOnly: true},
	} {
		if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeStopMarket, "sell", 0.1, 0, params); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%v: %v", params, err)
		}
	}
}
