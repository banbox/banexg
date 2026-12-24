package okx

import (
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// An accepted algo order request answered without an order id proves no refusal: the order may exist.
func TestCreateAlgoOrderEmptyAnswerIsUnknown(t *testing.T) {
	for _, data := range []string{`[]`, `[{"sCode":"0"}]`} {
		exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":"0","msg":"","data":` + data + `}`))
		}, MethodTradePostOrderAlgo)
		seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
		exg.Markets["BTC/USDT"].Precision = &banexg.Precision{Amount: 0.001, Price: 0.1, ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize}
		_, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeStopMarket, banexg.OdSideSell, 1, 0, map[string]interface{}{
			banexg.ParamStopLossPrice: 90.0, banexg.ParamClientOrderId: "cid"})
		if err == nil || err.Code != errs.CodeExecutionUnknown {
			t.Fatalf("%s: want execution unknown, got %v", data, err)
		}
	}
}
