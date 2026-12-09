package bybit

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestCreateOrderRejectsInexpressibleOrders(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	ensureBybitMarketPrecision(exg, "BTC/USDT:USDT")
	for _, tc := range []struct {
		odType string
		params map[string]interface{}
		code   int
	}{
		{"iceberg", nil, errs.CodeNotSupport},
		{banexg.OdTypeStopMarket, nil, errs.CodeParamRequired}, // must not become a plain market order
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "IOC"}, errs.CodeParamInvalid},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTriggerBy: "MarkPrice"}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamCost: 5.0}, errs.CodeNotSupport},
	} {
		if _, err := exg.CreateOrder("BTC/USDT:USDT", tc.odType, banexg.OdSideBuy, 1, 100, tc.params); err == nil || err.Code != tc.code {
			t.Fatalf("%s %v: got %v", tc.odType, tc.params, err)
		}
	}
}

func TestClientOrderIDTruncationKeepsRunes(t *testing.T) {
	id := (&Bybit{}).BuildClientOrderID("bot", 1, strings.Repeat("订", 20), false)
	if len(id) > bybitMaxClientOrderIDLen || !utf8.ValidString(id) {
		t.Fatalf("bad id %q (%d bytes)", id, len(id))
	}
}
