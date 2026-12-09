package bybit

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderParamErrors(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	ensureBybitMarketPrecision(exg, "BTC/USDT:USDT")
	for _, c := range []struct {
		params map[string]interface{}
		code   int
		want   string
	}{
		{map[string]interface{}{banexg.ParamTriggerPrice: 99.0, banexg.ParamTriggerDirection: 1}, errs.CodeParamInvalid, `"up" or "down"`},
		{map[string]interface{}{banexg.ParamTriggerPrice: 99.0, banexg.ParamTriggerBy: "MarkPrice"}, errs.CodeNotSupport, "[index last mark]"},
		{map[string]interface{}{banexg.ParamTriggerPrice: 99.0, banexg.ParamTakeProfitPrice: 110.0}, errs.CodeParamInvalid, "one trigger"},
		{map[string]interface{}{banexg.ParamTakeProfitPrice: 110.0}, errs.CodeParamInvalid, banexg.ParamStopLossPrice},
		{map[string]interface{}{"trailingDelta": 5.0}, errs.CodeParamInvalid, banexg.ParamTrailingDistance},
	} {
		_, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeStopMarket, banexg.OdSideSell, 1, 0, c.params)
		if err == nil || err.Code != c.code || !strings.Contains(err.Message(), c.want) {
			t.Fatalf("%v: %v", c.params, err)
		}
	}
}

func TestReadOnlyPostsNotRisky(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range readOnlyPosts {
		if exg.Apis[method].Risky {
			t.Fatalf("%s only reads", method)
		}
	}
	if !exg.Apis[MethodPrivatePostV5OrderCreate].Risky {
		t.Fatal("order create must stay risky")
	}
}
