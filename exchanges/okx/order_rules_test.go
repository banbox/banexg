package okx

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestTriggerKindFollowsType(t *testing.T) {
	exg, srv := optsTestOKX(t, `{"code":"0","data":[{"sCode":"0","algoId":"1"}]}`)
	for _, c := range []struct {
		odType string
		want   []string
		banned string
	}{
		{banexg.OdTypeTakeProfitLimit, []string{`"tpTriggerPx":"55000"`, `"tpOrdPx":"56000"`}, "slTriggerPx"},
		{banexg.OdTypeTakeProfitMarket, []string{`"tpTriggerPx":"55000"`, `"tpOrdPx":"-1"`}, "slTriggerPx"},
		{banexg.OdTypeStopMarket, []string{`"triggerPx":"55000"`, `"orderPx":"-1"`}, "56000"},
	} {
		if _, err := exg.CreateOrder("BTC/USDT", c.odType, banexg.OdSideSell, 1, 56000, map[string]interface{}{banexg.ParamTriggerPrice: 55000.0}); err != nil {
			t.Fatal(err)
		}
		reqs := srv.Reqs()
		body := reqs[len(reqs)-1].Body
		for _, w := range c.want {
			if !strings.Contains(body, w) {
				t.Fatalf("%s lacks %s: %s", c.odType, w, body)
			}
		}
		if strings.Contains(body, c.banned) {
			t.Fatalf("%s: %s", c.odType, body)
		}
	}
	sent := len(srv.Reqs())
	for _, c := range []struct {
		odType string
		price  float64
		params map[string]interface{}
		code   int
	}{
		{banexg.OdTypeStopLimit, 0, map[string]interface{}{banexg.ParamTriggerPrice: 55000.0}, errs.CodeParamRequired},
		{banexg.OdTypeStopLimit, 56000, map[string]interface{}{banexg.ParamTriggerPrice: 55000.0, banexg.ParamPostOnly: true}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, 56000, map[string]interface{}{banexg.ParamTriggerPrice: 55000.0, banexg.ParamTakeProfitPrice: 57000.0}, errs.CodeParamInvalid},
		{banexg.OdTypeLimit, 56000, map[string]interface{}{"trailingDelta": 10.0}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("BTC/USDT", c.odType, banexg.OdSideSell, 1, c.price, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%s %v: %v", c.odType, c.params, err)
		}
	}
	if len(srv.Reqs()) != sent {
		t.Fatal("rejected orders must not be sent")
	}
}
