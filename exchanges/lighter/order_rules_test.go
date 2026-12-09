package lighter

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, reqs := stub(t, nil)
	m := mustMarket(t, exg)
	sent := len(*reqs)
	for _, params := range []map[string]interface{}{
		{banexg.ParamTriggerPrice: 1400.0, banexg.ParamStopLossPrice: 1300.0},
		{"orderExpiry": 1},
		{ParamAccountIndex: "abc"},
		{ParamApiKeyIndex: true},
	} {
		if _, err := exg.CreateOrder("ETH/USDC:USDC", banexg.OdTypeLimit, "sell", 1, 1500, params); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%v: %v (market %s)", params, err, m.Symbol)
		}
	}
	for _, r := range (*reqs)[sent:] {
		if r.Method == "POST" {
			t.Fatalf("nothing may be sent: %v", r)
		}
	}
}
