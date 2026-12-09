package webull

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"strings"
	"testing"
)

func TestOrderRulesTriggers(t *testing.T) {
	exg, reqs := stubServer(t, nil, nil)
	n := len(*reqs)
	for _, typ := range []string{"market", "limit", "trailing_stop_market"} {
		_, err := exg.CreateOrder("AAPL.US", typ, "sell", 1, 100, map[string]interface{}{banexg.ParamTriggerPrice: 90.0})
		if err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%s with trigger: %v", typ, err)
		}
	}
	for _, r := range (*reqs)[n:] {
		if strings.Contains(r.Path, "/orders/") {
			t.Fatalf("rejected order sent: %s", r.Path)
		}
	}
}
