package deribit

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg := newTestExg(t)
	exg.Markets = banexg.MarketMap{} // assigned directly, so no instrument is fetched
	for _, m := range loadMarkets(t, exg) {
		exg.Markets[m.Symbol] = m
	}
	for _, c := range []struct {
		odType string
		price  float64
		params map[string]interface{}
		code   int
	}{
		{banexg.OdTypeStopLimit, 0, map[string]interface{}{banexg.ParamTriggerPrice: 45000.0}, errs.CodeParamRequired},
		{banexg.OdTypeTakeProfitLimit, 44000, map[string]interface{}{banexg.ParamStopLossPrice: 45000.0}, errs.CodeParamInvalid},
	} {
		if _, err := exg.CreateOrder("BTC/USD:BTC", c.odType, banexg.OdSideSell, 10, c.price, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%s %v: %v", c.odType, c.params, err)
		}
	}
}
