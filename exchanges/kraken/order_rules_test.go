package kraken

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, cp := newMockExchange(t, baseReplies)
	for _, c := range []struct {
		odType string
		price  float64
		params map[string]interface{}
		code   int
	}{
		{banexg.OdTypeStopLimit, 0, map[string]interface{}{banexg.ParamTriggerPrice: 29000.0}, errs.CodeParamRequired},
		{banexg.OdTypeStopMarket, 0, map[string]interface{}{banexg.ParamTakeProfitPrice: 29000.0}, errs.CodeParamInvalid},
		{banexg.OdTypeLimit, 28900, map[string]interface{}{"triggerSignal": "mark"}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("BTC/USD", c.odType, banexg.OdSideSell, 0.1, c.price, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%s %v: %v", c.odType, c.params, err)
		}
	}
	if cp.path == "/0/private/AddOrder" {
		t.Fatal("nothing may be sent")
	}
}
