package htx

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

func bodyHas(t *testing.T, r recorded, wants ...string) {
	t.Helper()
	body := strings.ReplaceAll(r.Body, " ", "")
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Fatalf("body lacks %s: %s", w, r.Body)
		}
	}
}

func TestLinearAlgoCreate(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{"POST /v5/algo/order": banexgtest.Fixture(t, "algo_create.json")})
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, banexg.OdSideSell, 0.002, 0, map[string]interface{}{
		banexg.ParamStopLossPrice: 49000.04, banexg.ParamClientOrderId: "9", banexg.ParamPositionSide: "long"})
	if err != nil || od.ID != "algo:1512871666507657216" || od.Type != banexg.OdTypeStopMarket || od.StopLossPrice != 49000 || od.TriggerPrice != 49000 {
		t.Fatalf("sl order %+v %v", od, err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v5/algo/order"), `"type":"sl"`, `"sl_trigger_price":"49000"`, `"volume":"2"`, `"side":"sell"`,
		`"contract_code":"BTC-USDT"`, `"margin_mode":"cross"`, `"algo_client_order_id":"9"`, `"position_side":"long"`)
	if strings.Contains(lastReq(reqs, "POST", "/v5/algo/order").Body, "sl_order_price") {
		t.Fatal("a market stop-loss carries no order price")
	}
	od, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 51000, map[string]interface{}{
		banexg.ParamTriggerPrice: 50500.0, banexg.ParamReduceOnly: true})
	if err != nil || od.Type != banexg.OdTypeStopLimit || od.Price != 51000 {
		t.Fatalf("trigger order %+v %v", od, err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v5/algo/order"), `"type":"trigger"`, `"trigger_price":"50500"`, `"price":"51000"`, `"reduce_only":1`)
	_, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.001, 51000, map[string]interface{}{
		banexg.ParamTakeProfitPrice: 52000.0, banexg.ParamPostOnly: true})
	if err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("post-only trigger must be rejected: %v", err)
	}
	_, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, banexg.OdSideSell, 0.001, 0, map[string]interface{}{
		banexg.ParamTakeProfitPrice: 52000.0, banexg.ParamStopLossPrice: 48000.0})
	if err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("two triggers must be rejected: %v", err)
	}
}

func TestSpotStopLimit(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"POST /v1/order/orders/place":          `{"status":"ok","data":"359548417862784"}`,
		"GET /v1/order/orders/438398393065481": banexgtest.Fixture(t, "spot_stop_order.json"),
	})
	od, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 3000, map[string]interface{}{banexg.ParamStopLossPrice: 3100.0})
	if err != nil || od.ID != "359548417862784" || od.Type != banexg.OdTypeStopLimit || od.TriggerPrice != 3100 {
		t.Fatalf("stop order %+v %v", od, err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v1/order/orders/place"), `"type":"buy-stop-limit"`, `"stop-price":"3100"`, `"operator":"gte"`, `"price":"3000"`)
	if _, err = exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.1, 3000, map[string]interface{}{banexg.ParamTakeProfitPrice: 3100.0}); err != nil {
		t.Fatal(err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v1/order/orders/place"), `"type":"sell-stop-limit"`, `"operator":"gte"`)
	if _, err = exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.1, 3000, map[string]interface{}{
		banexg.ParamStopLossPrice: 2900.0, banexg.ParamTimeInForce: "FOK"}); err != nil {
		t.Fatal(err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/v1/order/orders/place"), `"type":"sell-stop-limit-fok"`, `"operator":"lte"`)
	for name, call := range map[string]func() *errs.Error{
		"market trigger": func() *errs.Error {
			_, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, banexg.OdSideSell, 0.1, 0, map[string]interface{}{banexg.ParamStopLossPrice: 2900.0})
			return err
		},
		"reduce only": func() *errs.Error {
			_, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.1, 3000, map[string]interface{}{banexg.ParamReduceOnly: true})
			return err
		},
	} {
		if err := call(); err == nil || err.Code != errs.CodeNotSupport {
			t.Errorf("%s must be NotSupport: %v", name, err)
		}
	}
	got, err := exg.FetchOrder("BTC/USDT", "438398393065481", nil)
	if err != nil || got.Status != banexg.OdStatusOpen || got.Type != banexg.OdTypeStopLimit || got.TriggerPrice != 3100 ||
		got.StopLossPrice != 3100 || got.Price != 3000 || got.Amount != 0.1 {
		t.Fatalf("stop order query %+v %v", got, err)
	}
}

func TestAlgoQueryAndCancel(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"GET /v5/algo/order":          banexgtest.Fixture(t, "algo_order.json"),
		"GET /v5/algo/order/opens":    banexgtest.Fixture(t, "algo_order.json"),
		"GET /v5/algo/order/history":  banexgtest.Fixture(t, "algo_order.json"),
		"POST /v5/algo/cancel_orders": banexgtest.Fixture(t, "algo_cancel.json"),
	})
	od, err := exg.FetchOrder("BTC/USDT:USDT", "algo:1513832307038027776", nil)
	if err != nil || od.ID != "algo:1513832307038027776" || od.ClientOrderID != "55" || od.Status != banexg.OdStatusOpen ||
		od.Type != banexg.OdTypeTakeProfitMarket || od.TakeProfitPrice != 101000 || !near(od.Amount, 0.002) || od.Side != "sell" ||
		od.PositionSide != "long" || !od.ReduceOnly || od.Price != 0 {
		t.Fatalf("algo order %+v %v", od, err)
	}
	if r := lastReq(reqs, "GET", "/v5/algo/order"); !strings.Contains(r.Query, "algo_id=1513832307038027776") || !strings.Contains(r.Query, "type=trigger") {
		t.Fatalf("query %s", r.Query)
	}
	opens, err := exg.FetchOpenOrders("BTC/USDT:USDT", 0, 0, map[string]interface{}{banexg.ParamAlgoOrder: true})
	if err != nil || len(opens) != 3 { // one request per algo type
		t.Fatalf("open algo orders %d %v", len(opens), err)
	}
	if r := lastReq(reqs, "GET", "/v5/algo/order/opens"); !strings.Contains(r.Query, "contract_code=BTC-USDT") || !strings.Contains(r.Query, "type=tp") {
		t.Fatalf("opens query %s", r.Query)
	}
	if _, err = exg.FetchOrders("BTC/USDT:USDT", 1, 0, map[string]interface{}{banexg.ParamAlgoOrder: true}); err != nil {
		t.Fatal(err)
	}
	if r := lastReq(reqs, "GET", "/v5/algo/order/history"); !strings.Contains(r.Query, "states=effective%2Ccanceled") || !strings.Contains(r.Query, "start_time=1") {
		t.Fatalf("history query %s", r.Query)
	}
	res, err := exg.CancelOrder("algo:1329854623927160832", "BTC/USDT:USDT", nil)
	if err != nil || res.Status != banexg.OdStatusCanceled || res.ID != "algo:1329854623927160832" {
		t.Fatalf("cancel %+v %v", res, err)
	}
	r := lastReq(reqs, "POST", "/v5/algo/cancel_orders")
	if !strings.HasPrefix(r.Body, "[{") {
		t.Fatalf("cancel body must be a JSON array: %s", r.Body)
	}
	bodyHas(t, r, `"algo_id":"1329854623927160832"`, `"contract_code":"BTC-USDT"`)
}
