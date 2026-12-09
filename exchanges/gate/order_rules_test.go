package gate

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

// A sell take_profit_* with triggerPrice fires on a rise, a sell stop_* on a fall; market types carry no price.
func TestTriggerKindFollowsType(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{"POST /futures/usdt/price_orders": {201, `{"id":1}`}})
	for odType, rule := range map[string]string{banexg.OdTypeTakeProfitMarket: `"rule":1`, banexg.OdTypeStopMarket: `"rule":2`} {
		if _, err := exg.CreateOrder("BTC/USDT:USDT", odType, banexg.OdSideSell, 0.001, 60000, map[string]interface{}{banexg.ParamTriggerPrice: 55000.0}); err != nil {
			t.Fatal(err)
		}
		body := strings.ReplaceAll((*reqs)[len(*reqs)-1].Body, " ", "")
		if !strings.Contains(body, rule) || !strings.Contains(body, `"price":"0"`) {
			t.Fatalf("%s: %s", odType, body)
		}
	}
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeStopLimit, banexg.OdSideSell, 0.001, 0, map[string]interface{}{banexg.ParamTriggerPrice: 55000.0}); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("stop_limit without price: %v", err)
	}
}
