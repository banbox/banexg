package bitget

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestTriggerKindFollowsType(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"orderId":"1"}`), MethodMixPostTpslOrder, MethodMixPostPlanOrder)
	seedMarkets(exg)
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeTakeProfitMarket, "sell", 0.01, 0, map[string]interface{}{banexg.ParamTriggerPrice: 50000.0}); err != nil {
		t.Fatal(err)
	}
	expectBody(t, c.last(), map[string]string{"planType": PlanProfit, "triggerPrice": "50000", "holdSide": "buy"}, "executePrice")
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeStopLimit, "sell", 0.01, 0, map[string]interface{}{banexg.ParamTriggerPrice: 40000.0}); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("stop_limit without price: %v", err)
	}
}
