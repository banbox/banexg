package pacifica

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestTriggerPriceNeverDropped(t *testing.T) {
	f := newFake(t)
	exg, _ := newTestExg(t, f, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	sent := len(f.reqs)
	for _, c := range []struct {
		odType string
		params map[string]interface{}
		code   int
	}{
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTriggerPrice: 90000.0}, errs.CodeParamInvalid},
		{banexg.OdTypeMarket, map[string]interface{}{banexg.ParamTriggerPrice: 90000.0}, errs.CodeParamInvalid},
		{banexg.OdTypeTakeProfitMarket, map[string]interface{}{banexg.ParamTriggerPrice: 90000.0}, errs.CodeNotSupport},
		{banexg.OdTypeStopMarket, map[string]interface{}{banexg.ParamTakeProfitPrice: 90000.0}, errs.CodeParamInvalid},
		{banexg.OdTypeMarket, map[string]interface{}{"slippagePercent": 1}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("BTC/USDC:USDC", c.odType, banexg.OdSideSell, 0.1, 100000, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%s %v: %v", c.odType, c.params, err)
		}
	}
	if len(f.reqs) != sent {
		t.Fatal("nothing may be sent")
	}
}
