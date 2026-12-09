package mexc

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, _ := stubServer(t, nil)
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "buy", 1, 0, map[string]interface{}{
		banexg.ParamPositionSide: "long", banexg.ParamReduceOnly: true}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("reduceOnly on the opening side must not close the short: %v", err)
	}
	// positionSide both is accepted by EditOrder (it fails later, on the missing route)
	if _, err := exg.EditOrder("BTC/USDT:USDT", "1", "buy", 1, 100, map[string]interface{}{banexg.ParamPositionSide: "both"}); err != nil && err.Code == errs.CodeNotSupport {
		t.Fatalf("positionSide both: %v", err)
	}
}
