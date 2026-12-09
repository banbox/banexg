package bingx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestUnwrapAndTif(t *testing.T) {
	e, _, _ := loadMarkets(t)
	for method, want := range map[string][2]string{
		MethodSpotGetSymbols: {`{"code":0,"data":[1]}`, `[1]`},
		MethodPostListenKey:  {`{"listenKey":"k"}`, `{"listenKey":"k"}`}, // no envelope
	} {
		if got, err := unwrap(e.Apis[method], want[0]); err != nil || got != want[1] {
			t.Fatalf("%s: %q %v", method, got, err)
		}
	}
	parse := func(args map[string]interface{}) (*banexg.OrderOpts, *errs.Error) {
		return e.ParseOrderOpts(args, nil, banexg.OrdTif|banexg.OrdPostOnly)
	}
	if _, err := parse(map[string]interface{}{banexg.ParamTimeInForce: banexg.TimeInForceIOC, banexg.ParamPostOnly: true}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("postOnly+IOC: %v", err)
	}
	o, err := parse(map[string]interface{}{banexg.ParamTimeInForce: banexg.TimeInForcePO})
	if err != nil || !o.PostOnly {
		t.Fatalf("PO: %v %v", o, err)
	}
	if tif, err := wireTif(banexg.OdTypeLimit, o.TimeInForce, o.PostOnly); err != nil || tif != "PostOnly" {
		t.Fatalf("PO: %s %v", tif, err)
	}
}
