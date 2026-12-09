package ctrader

import (
	"encoding/json"
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	f := newFake(t)
	f.routes[ptOrderDetails] = json.RawMessage(`{"order":{"orderId":700,"tradeData":{"symbolId":1,"volume":100000,"tradeSide":2},"orderType":6,"orderStatus":1,"stopPrice":1.05}}`)
	f.routes[ptAmendOrderReq] = func(req Frame) []Frame {
		od := `{"orderId":700,"tradeData":{"symbolId":1,"volume":100000,"tradeSide":2},"orderType":6,"orderStatus":1,"stopPrice":1.04}`
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(execEvent(exOrderReplaced, od, "", "")))}
	}
	exg := newExg(t, f, nil)
	mk, _ := exg.LoadMarkets(false, nil)
	plan := func(odType, side string, price float64, args map[string]interface{}) (*plan, *errs.Error) {
		return exg.planOrder(mk["EUR/USD"], odType, side, 1000, price, 0, false, args)
	}
	trig := func() map[string]interface{} { return map[string]interface{}{banexg.ParamTriggerPrice: 1.05} }
	for _, c := range []struct {
		typ, side string
		price     float64
		args      map[string]interface{}
	}{
		{"market", "buy", 1.06, trig()}, {"limit", "buy", 1.06, trig()},
		{"stop_limit", "buy", 1.04, trig()}, {"stop_limit", "sell", 1.06, trig()}, // limit on the wrong side of the stop
		{"stop_limit", "buy", 1.06, map[string]interface{}{banexg.ParamTriggerPrice: 1.05, ParamSlippageInPoints: 10}},
		{"limit", "buy", 1.06, map[string]interface{}{"trailingStop": true}},
	} {
		if _, err := plan(c.typ, c.side, c.price, c.args); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	pl, err := plan("stop_market", "sell", 1.09, trig())
	if err != nil || pl.body["stopPrice"] != 1.05 {
		t.Fatalf("triggerPrice wins over price: %v %v", pl, err)
	}
	// editing a sell stop limit: triggerPrice is the stop, price the limit below it
	if _, err = exg.EditOrder("EUR/USD", "700", "", 0, 1.039, map[string]interface{}{banexg.ParamTriggerPrice: 1.04}); err != nil {
		t.Fatal(err)
	}
	if b := f.body(t, ptAmendOrderReq, 0); b["stopPrice"] != 1.04 || b["slippageInPoints"] != 100.0 {
		t.Fatalf("%v", b)
	}
}
