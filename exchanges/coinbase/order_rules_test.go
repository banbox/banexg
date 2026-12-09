package coinbase

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, reqs, _ := stubServer(t, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	sent := len(*reqs)
	for _, c := range []struct {
		params map[string]interface{}
		code   int
	}{
		{map[string]interface{}{banexg.ParamStopLossPrice: 45000.0}, errs.CodeParamInvalid},
		{map[string]interface{}{banexg.ParamTriggerPrice: 45000.0, banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "GTD", banexg.ParamGoodTillDate: int64(2000000000000)}, errs.CodeNotSupport},
		{map[string]interface{}{"endTime": "2030-01-01T00:00:00Z"}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("BTC/USD", banexg.OdTypeTakeProfitLimit, banexg.OdSideSell, 1, 44000, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%v: %v", c.params, err)
		}
	}
	if len(*reqs) != sent {
		t.Fatal("nothing may be sent")
	}
}
