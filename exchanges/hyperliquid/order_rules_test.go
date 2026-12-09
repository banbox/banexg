package hyperliquid

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestTriggerPriceNeverDropped(t *testing.T) {
	f := newFake(t)
	exg := newTestExg(t, f, nil)
	for _, c := range []struct {
		odType string
		params map[string]interface{}
	}{
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTriggerPrice: 59000.0}},
		{banexg.OdTypeMarket, map[string]interface{}{banexg.ParamTriggerPrice: 59000.0}},
		{banexg.OdTypeStopLimit, map[string]interface{}{banexg.ParamTriggerPrice: 59000.0, banexg.ParamPostOnly: true}},
		{banexg.OdTypeStopMarket, map[string]interface{}{banexg.ParamTakeProfitPrice: 59000.0}},
		{banexg.OdTypeLimit, map[string]interface{}{ParamVaultAddress: true}},
	} {
		if _, err := exg.CreateOrder("BTC/USDC:USDC", c.odType, banexg.OdSideSell, 0.01, 60000, c.params); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%s %v: %v", c.odType, c.params, err)
		}
	}
	if len(f.exchReqs) != 0 {
		t.Fatalf("nothing may be sent: %v", f.exchReqs)
	}
}
