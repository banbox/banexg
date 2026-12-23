package binance

import (
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

// eapi accepts LIMIT orders only; no trigger, market, position side or margin fields: everything else is refused
// before a request is made. https://developers.binance.com/docs/derivatives/options-trading/trade/New-Order
func TestOptionOrderTypes(t *testing.T) {
	type p = map[string]interface{}
	refused := []struct {
		odType string
		params p
	}{
		{banexg.OdTypeMarket, nil},
		{banexg.OdTypeStopMarket, p{banexg.ParamStopLossPrice: 90.0}},
		{banexg.OdTypeStopLimit, p{banexg.ParamStopLossPrice: 90.0}},
		{banexg.OdTypeTakeProfitMarket, p{banexg.ParamTakeProfitPrice: 90.0}},
		{banexg.OdTypeTakeProfitLimit, p{banexg.ParamTakeProfitPrice: 90.0}},
		{banexg.OdTypeTrailingStopMarket, p{banexg.ParamCallbackRate: 1.0}},
		{banexg.OdTypeLimit, p{banexg.ParamStopLossPrice: 90.0}},
		{banexg.OdTypeLimit, p{banexg.ParamTakeProfitPrice: 90.0}},
		{banexg.OdTypeLimit, p{banexg.ParamTriggerPrice: 90.0}},
		{banexg.OdTypeLimit, p{banexg.ParamPositionSide: banexg.PosSideLong}},
		{banexg.OdTypeLimit, p{banexg.ParamMarginMode: banexg.MarginCross}},
		{banexg.OdTypeLimit, p{banexg.ParamClosePosition: true}},
		{banexg.OdTypeLimit, p{banexg.ParamCost: 10.0}},
	}
	e, stub := qaExchange(t, func(*banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(`{"orderId":1,"symbol":"BTC-270101-57500-C","status":"NEW"}`)
	})
	for _, c := range refused {
		params := p{}
		for k, v := range c.params {
			params[k] = v
		}
		if _, err := e.CreateOrder(qaOption, c.odType, banexg.OdSideSell, 0.01, 100, params); err == nil || err.Code == errs.CodeRunTime {
			t.Errorf("%s %v: %v", c.odType, c.params, err)
		}
	}
	if n := len(stub.Reqs()); n != 0 {
		t.Fatalf("%d refused orders were sent: %+v", n, stub.Reqs())
	}
	if _, err := e.CreateOrder(qaOption, banexg.OdTypeLimit, banexg.OdSideSell, 0.01, 100,
		p{banexg.ParamPostOnly: true, banexg.ParamReduceOnly: true, banexg.ParamRetry: 0}); err != nil {
		t.Fatal(err)
	}
	req := stub.Last("POST", "/order")
	q, _ := url.ParseQuery(req.Query + "&" + req.Body)
	if q.Get("type") != "LIMIT" || q.Get("timeInForce") != "GTX" || q.Get("reduceOnly") != "true" || q.Has("stopPrice") {
		t.Fatalf("wire: %s %s", req.Query, req.Body)
	}
}
