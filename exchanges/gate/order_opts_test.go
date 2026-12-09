package gate

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Orders Gate cannot express are rejected instead of being sent as something else.
func TestCreateOrderRejects(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	const sym = "BTC/USDT:USDT"
	for _, tc := range []struct {
		odType string
		params map[string]interface{}
		code   int
	}{
		{banexg.OdTypeTrailingStopMarket, nil, errs.CodeNotSupport},
		{banexg.OdTypeStopMarket, nil, errs.CodeParamRequired},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "IOC"}, errs.CodeParamInvalid},
		{banexg.OdTypeStopMarket, map[string]interface{}{banexg.ParamTriggerPrice: 1.0, banexg.ParamTriggerBy: banexg.TriggerByBid}, errs.CodeNotSupport},
	} {
		if _, err := exg.CreateOrder(sym, tc.odType, banexg.OdSideSell, 1, 50000, tc.params); err == nil || err.Code != tc.code {
			t.Fatalf("%s %v: got %v", tc.odType, tc.params, err)
		}
	}
	for _, r := range *reqs {
		if r.Method == "POST" {
			t.Fatalf("rejected order was sent: %+v", r)
		}
	}
}
