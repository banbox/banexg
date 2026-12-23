package binance

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// The live venue answers -2013 for about a second after it accepted an algo order.
func TestFetchNewAlgoOrderNotVisibleYet(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"code":-2013,"msg":"Order does not exist."}`)
			return
		}
		fmt.Fprint(w, `{"algoId":3000002613152258,"clientAlgoId":"c1","algoType":"CONDITIONAL","orderType":"STOP_MARKET","symbol":"BTCUSDT","side":"BUY","algoStatus":"NEW","quantity":"1","triggerPrice":"100","createTime":1798007151218}`)
	})
	market := e.Markets["BTC/USDT:USDT"]
	market.Contract = true
	market.Precision = &banexg.Precision{Price: 0.1, Amount: 0.001, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	market.Info = banexg.InfoOf(map[string]interface{}{"orderTypes": []interface{}{"STOP_MARKET"}})
	od, err := e.CreateOrder(market.Symbol, banexg.OdTypeStopMarket, banexg.OdSideBuy, 1, 0, map[string]interface{}{banexg.ParamTriggerPrice: 100.0, banexg.ParamClientOrderId: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		id     string
		params map[string]interface{}
		code   int
	}{
		{od.ID, nil, errs.CodeExecutionUnknown},
		{"", map[string]interface{}{banexg.ParamClientOrderId: "c1", banexg.ParamAlgoOrder: true}, errs.CodeExecutionUnknown},
		{"algo:1", nil, errs.CodeOrderNotFound},
	} {
		if _, err := e.FetchOrder(market.Symbol, q.id, q.params); err == nil || err.Code != q.code {
			t.Fatalf("%q %v: %v", q.id, q.params, err)
		}
	}
}
