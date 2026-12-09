package alpaca

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"strings"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /v2/orders/1": ok(`{"id":"1","type":"stop"}`),
		"PATCH /v2/orders/1": ok(`{"id":"2"}`)})
	for _, typ := range []string{"market", "limit", "trailing_stop_market"} {
		_, err := exg.CreateOrder("AAPL.US", typ, "sell", 1, 100, map[string]interface{}{banexg.ParamTriggerPrice: 90.0})
		if err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%s with trigger: %v", typ, err)
		}
	}
	if _, err := exg.CreateOrder("AAPL.US", "limit", "sell", 1, 100, map[string]interface{}{banexg.ParamTrailingDistance: 1.0}); err == nil {
		t.Fatal("trailing distance on a limit order")
	}
	if _, err := exg.EditOrder("AAPL.US", "1", "sell", 0, 95, map[string]interface{}{banexg.ParamTriggerPrice: 90.0}); err != nil {
		t.Fatal(err)
	}
	if b := last(reqs).Body; !strings.Contains(b, `"stop_price":"90"`) || strings.Contains(b, "95") {
		t.Fatalf("triggerPrice must be the new stop: %s", b)
	}
}
