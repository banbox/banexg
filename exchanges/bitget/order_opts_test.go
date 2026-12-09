package bitget

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestCreateOrderRejectsAndTriggerOptions(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"orderId":"1"}`), MethodMixPostPlanOrder, MethodMixPostPlaceOrder, MethodSpotPostPlaceOrder)
	seedMarkets(exg)
	const sym = "BTC/USDT:USDT"
	for _, tc := range []struct {
		symbol, odType string
		params         map[string]interface{}
		code           int
	}{
		{sym, banexg.OdTypeTrailingStopMarket, nil, errs.CodeNotSupport},
		{sym, banexg.OdTypeStopMarket, nil, errs.CodeParamRequired}, // must not become a plain order
		{sym, banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "IOC"}, errs.CodeParamInvalid},
		{sym, banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTriggerBy: banexg.TriggerByLast}, errs.CodeParamInvalid},
		{"BTC/USDT", banexg.OdTypeLimit, map[string]interface{}{banexg.ParamReduceOnly: true}, errs.CodeNotSupport},
	} {
		if _, err := exg.CreateOrder(tc.symbol, tc.odType, "buy", 0.01, 45000, tc.params); err == nil || err.Code != tc.code {
			t.Fatalf("%s %v: got %v", tc.odType, tc.params, err)
		}
	}
	if len(c.reqs) != 0 {
		t.Fatalf("rejected orders were sent: %v", c.reqs)
	}
	if _, err := exg.CreateOrder(sym, banexg.OdTypeStopMarket, "buy", 0.01, 0, map[string]interface{}{
		banexg.ParamTriggerPrice: 45100.0, banexg.ParamTriggerBy: banexg.TriggerByLast,
	}); err != nil {
		t.Fatal(err)
	}
	expectBody(t, c.last(), map[string]string{"orderType": "market", "triggerType": "fill_price"}, "price", banexg.ParamTriggerBy)
}
