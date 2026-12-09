package tqsdk

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"testing"
)

func TestOrderRulesParams(t *testing.T) {
	e := loadedExg(t)
	for _, args := range []map[string]interface{}{{"priceType": "BEST"}, {"closeToday": true}} {
		if _, err := e.CreateOrder("SR2701", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 5300, args); err == nil || err.Code != errs.CodeParamInvalid {
			t.Fatalf("%v: %v", args, err)
		}
	}
	m, err := e.GetMarket("SR2701")
	if err != nil {
		t.Fatal(err)
	}
	// a stop order must never become an immediate best-price order
	if _, err = priceCond(m, banexg.OdTypeStopMarket, 5300, "", map[string]interface{}{ParamOrderPriceType: "BEST"}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatal(err)
	}
}
