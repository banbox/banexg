package binance

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// A spot validation-only order places nothing: binance answers {} and that is success, not an order of unknown fate.
func TestCreateSpotTestOrderAcceptsEmptyAnswer(t *testing.T) {
	var path string
	var sentTest bool
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		r.ParseForm()
		_, sentTest = r.Form["test"]
		w.Write([]byte(`{}`))
	})
	e.Hosts.Prod[HostPrivate] = e.Hosts.Prod[HostFApiPrivate]
	e.Markets["BTC/USDT"] = &banexg.Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true,
		Precision: &banexg.Precision{Amount: 0.001, Price: 0.1, ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize}}
	e.Markets["BTC/USDT"].Info = banexg.InfoOf(map[string]interface{}{"orderTypes": []string{"LIMIT"}})
	order, err := e.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, map[string]interface{}{
		ParamTest: true, banexg.ParamClientOrderId: "probe", banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || order == nil || order.ID != "" || order.ClientOrderID != "probe" || order.Symbol != "BTC/USDT" {
		t.Fatalf("test order: %+v %v", order, err)
	}
	if path != "/order/test" || sentTest {
		t.Fatalf("request %s, test sent as a venue parameter: %v", path, sentTest)
	}
}

// An algo order answer without an algoId does not prove an order was created.
func TestCreateAlgoOrderWithoutIDIsUnknown(t *testing.T) {
	var calls []string
	e := algoRouteExchange(t, &calls, new([]url.Values), `{}`)
	_, err := e.CreateOrder("BTC/USDT:USDT", banexg.OdTypeStopMarket, banexg.OdSideSell, 1, 0, map[string]interface{}{
		banexg.ParamStopLossPrice: 90.0, banexg.ParamClientOrderId: "cid"})
	if err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("want execution unknown, got %v (%v)", err, calls)
	}
}
