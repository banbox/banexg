package banexg

import (
	"strings"
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestOneTrigger(t *testing.T) {
	for _, c := range []struct {
		odType string
		opts   OrderOpts
		price  float64
		tp     bool
		code   int
	}{
		{OdTypeTakeProfitMarket, OrderOpts{TriggerPrice: 5}, 5, true, 0},
		{OdTypeStopLimit, OrderOpts{TriggerPrice: 5}, 5, false, 0},
		{OdTypeLimit, OrderOpts{TriggerPrice: 5}, 5, false, 0},
		{OdTypeLimit, OrderOpts{TakeProfitPrice: 5}, 5, true, 0},
		{OdTypeMarket, OrderOpts{}, 0, false, 0},
		{OdTypeStopMarket, OrderOpts{}, 0, false, errs.CodeParamRequired},
		{OdTypeStopMarket, OrderOpts{TakeProfitPrice: 5}, 0, false, errs.CodeParamInvalid},
		{OdTypeTakeProfitLimit, OrderOpts{StopLossPrice: 5}, 0, false, errs.CodeParamInvalid},
		{OdTypeStopLimit, OrderOpts{StopLossPrice: 5, TriggerPrice: 6}, 0, false, errs.CodeParamInvalid},
		{OdTypeLimit, OrderOpts{TakeProfitPrice: 5, TriggerPrice: 6}, 0, false, errs.CodeParamInvalid},
	} {
		price, tp, err := c.opts.OneTrigger(c.odType)
		code := 0
		if err != nil {
			code = err.Code
		}
		if price != c.price || tp != c.tp || code != c.code {
			t.Fatalf("%s %+v: %v %v %v", c.odType, c.opts, price, tp, err)
		}
	}
}

func TestOrderOptStrictness(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{Name: "t"}}
	for _, key := range []string{ParamReduceOnly, ParamPostOnly, ParamClientOrderId, ParamPositionSide} {
		if _, err := e.ParseOrderOpts(map[string]interface{}{key: []int{1}}, nil, OrdReduceOnly|OrdPostOnly|OrdClientID|OrdPosSide); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%s of a wrong type: %v", key, err)
		}
	}
	args := map[string]interface{}{ParamPositionSide: "BOTH"}
	if o, err := e.ParseOrderOpts(args, nil, 0); err != nil || o.PositionSide != "" || len(args) != 0 {
		t.Fatalf("positionSide both on a one-way venue: %+v %v", o, err)
	}
	if _, err := e.ParseOrderOpts(map[string]interface{}{ParamPositionSide: "long"}, nil, 0); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("positionSide long: %v", err)
	}
	_, err := e.ParseOrderOpts(map[string]interface{}{ParamTriggerDirection: 1}, nil, OrdTriggerDir)
	if err == nil || !strings.Contains(err.Message(), `"up" or "down"`) {
		t.Fatalf("native triggerDirection: %v", err)
	}
	if _, err := PopTriggerBy(map[string]interface{}{ParamTriggerBy: true}, nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("wrong typed triggerBy: %v", err)
	}
	if err := RejectRenamed(map[string]interface{}{"workingType": 1}, "workingType", ParamTriggerBy); err == nil || !strings.Contains(err.Message(), ParamTriggerBy) {
		t.Fatalf("renamed: %v", err)
	}
}
