package binance

import (
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestPostOnlyTriggerOrders(t *testing.T) {
	var form url.Values
	sent := 0
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		body, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(body))
		for k, v := range r.Form {
			form[k] = v
		}
		sent++
		// an algo order answers with algoId, a plain one with orderId
		_, _ = w.Write([]byte(`{"algoId":43,` + completeOrderJSON("0", "0")[1:]))
	})
	prec := &banexg.Precision{Price: 0.1, Amount: 0.001, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	info := banexg.InfoOf(map[string]interface{}{"orderTypes": []interface{}{"LIMIT", "MARKET", "STOP", "STOP_MARKET", "TAKE_PROFIT", "STOP_LOSS_LIMIT", "LIMIT_MAKER"}})
	lin := e.Markets["BTC/USDT:USDT"]
	lin.Precision, lin.Info, lin.Contract = prec, info, true
	e.Markets["BTC/USDT"] = &banexg.Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true, Precision: prec, Info: info}
	for _, odType := range []string{banexg.OdTypeStopLimit, banexg.OdTypeTakeProfitLimit} {
		if _, err := e.CreateOrder("BTC/USDT:USDT", odType, banexg.OdSideSell, 1, 100, map[string]interface{}{banexg.ParamTriggerPrice: 99.0, banexg.ParamPostOnly: true}); err != nil {
			t.Fatal(err)
		}
		if form.Get("timeInForce") != "GTX" || form.Get("triggerPrice") != "99" {
			t.Fatalf("%s must stay post only: %v", odType, form)
		}
	}
	sent = 0
	for _, c := range []struct {
		symbol, odType string
		params         map[string]interface{}
		code           int
	}{
		{"BTC/USDT", banexg.OdTypeStopLimit, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot, banexg.ParamTriggerPrice: 99.0, banexg.ParamPostOnly: true}, errs.CodeNotSupport},
		{"BTC/USDT", banexg.OdTypeLimit, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot, banexg.ParamTriggerPrice: 99.0, banexg.ParamPostOnly: true}, errs.CodeNotSupport},
		{"BTC/USDT:USDT", banexg.OdTypeStopMarket, map[string]interface{}{banexg.ParamTriggerPrice: 99.0, banexg.ParamPostOnly: true}, errs.CodeParamInvalid},
		{"BTC/USDT:USDT", banexg.OdTypeTakeProfitMarket, map[string]interface{}{banexg.ParamStopLossPrice: 99.0}, errs.CodeParamInvalid},
		{"BTC/USDT:USDT", banexg.OdTypeLimit, map[string]interface{}{banexg.ParamStopLossPrice: 99.0, banexg.ParamTakeProfitPrice: 110.0}, errs.CodeParamInvalid},
		{"BTC/USDT:USDT", banexg.OdTypeLimit, map[string]interface{}{"trailingDelta": 10}, errs.CodeParamInvalid},
		{"BTC/USDT:USDT", banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPositionSide: "short", banexg.ParamReduceOnly: true}, errs.CodeParamInvalid},
	} {
		if _, err := e.CreateOrder(c.symbol, c.odType, banexg.OdSideSell, 1, 100, c.params); err == nil || err.Code != c.code {
			t.Fatalf("%s %s %v: %v", c.symbol, c.odType, c.params, err)
		}
	}
	if sent != 0 {
		t.Fatalf("rejected orders were sent: %d", sent)
	}
}
