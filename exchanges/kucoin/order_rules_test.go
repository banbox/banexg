package kucoin

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestOrderRules(t *testing.T) {
	exg, _ := stubServer(t, nil)
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, "sell", 0.01, 50000, map[string]interface{}{
		banexg.ParamTriggerPrice: 45000.0, banexg.ParamStopLossPrice: 46000.0, banexg.ParamLeverage: 5}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("two stop prices: %v", err)
	}
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, "sell", 0.01, 0, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("limit without price: %v", err)
	}
}
