package bitget

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type captured struct {
	mu    sync.Mutex
	reqs  []map[string]interface{} // body (POST) or query (GET) of every request
	paths []string
}

func (c *captured) last() map[string]interface{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reqs[len(c.reqs)-1]
}

// orderServer records requests and answers every call with the given data payload.
func orderServer(t *testing.T, c *captured, data string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := map[string]interface{}{}
		if r.Method == "POST" {
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &req); err != nil {
				t.Errorf("bad json body %q: %v", raw, err)
			}
			if r.Header.Get("ACCESS-SIGN") == "" {
				t.Errorf("order request must be signed")
			}
		} else {
			for k := range r.URL.Query() {
				req[k] = r.URL.Query().Get(k)
			}
		}
		c.mu.Lock()
		c.reqs = append(c.reqs, req)
		c.paths = append(c.paths, strings.TrimPrefix(r.URL.Path, "/api/v2/"))
		c.mu.Unlock()
		_, _ = w.Write([]byte(ok(data)))
	}
}

func expectBody(t *testing.T, got map[string]interface{}, want map[string]string, absent ...string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("field %s: got %v want %s (body %v)", k, got[k], v, got)
		}
	}
	for _, k := range absent {
		if _, has := got[k]; has {
			t.Fatalf("field %s must be absent (body %v)", k, got)
		}
	}
}

func TestCreateOrderSpot(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"orderId":"1001","clientOid":"my1"}`), MethodSpotPostPlaceOrder)
	seedMarkets(exg)
	od, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, "BUY", 0.1234567, 100.456, map[string]interface{}{
		banexg.ParamClientOrderId: "my1", banexg.ParamTimeInForce: "IOC", "tpslType": "normal",
	})
	if err != nil || od.ID != "1001" || od.ClientOrderID != "my1" || od.Status != banexg.OdStatusOpen || od.Side != "buy" {
		t.Fatalf("spot limit: %v %+v", err, od)
	}
	expectBody(t, c.last(), map[string]string{
		"symbol": "BTCUSDT", "side": "buy", "orderType": "limit", "force": "ioc", "size": "0.123456", "price": "100.46",
		"clientOid": "my1", "tpslType": "normal", // raw params pass through
	}, "productType", "marginCoin")
	if c.paths[0] != "spot/trade/place-order" {
		t.Fatalf("path %s", c.paths[0])
	}

	// post only
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, "sell", 1, 100, map[string]interface{}{banexg.ParamPostOnly: true}); err != nil {
		t.Fatalf("post only: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"force": "post_only", "side": "sell"})

	// market buy is sized in quote currency
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 55.555}); err != nil {
		t.Fatalf("market buy cost: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"orderType": "market", "size": "55.55"}, "price", "force")
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, "buy", 2, 100, nil); err != nil {
		t.Fatalf("market buy price: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"size": "200"})
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, "buy", 2, 0, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("market buy without cost must fail: %v", err)
	}
	// market sell is sized in base currency
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, "sell", 0.5, 0, nil); err != nil {
		t.Fatalf("market sell: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"size": "0.5", "side": "sell"})
}

func TestCreateOrderMixOneWayAndHedge(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"orderId":"2002","clientOid":"c2"}`), MethodMixPostPlaceOrder)
	seedMarkets(exg)
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, "sell", 0.0123, 46000.04, map[string]interface{}{
		banexg.ParamReduceOnly: true, banexg.ParamClientOrderId: "c2", "presetStopLossPrice": "47000",
	})
	if err != nil || od.ID != "2002" || !od.ReduceOnly {
		t.Fatalf("one-way: %v %+v", err, od)
	}
	expectBody(t, c.last(), map[string]string{
		"symbol": "BTCUSDT", "productType": "usdt-futures", "marginCoin": "USDT", "marginMode": "crossed", "side": "sell",
		"orderType": "limit", "force": "gtc", "size": "0.012", "price": "46000", "reduceOnly": "YES", "clientOid": "c2",
		"presetStopLossPrice": "47000",
	}, "tradeSide")

	// hedge mode: positionSide selects tradeSide, reduceOnly is not sent (and is rejected on the opening side); the sent side is the position
	// direction (close long = buy+close), not the trade direction
	for _, tc := range []struct{ side, pos, trade, apiSide string }{
		{"buy", "long", "open", "buy"}, {"sell", "long", "close", "buy"}, {"sell", "short", "open", "sell"}, {"buy", "short", "close", "sell"},
	} {
		if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, tc.side, 0.01, 0, map[string]interface{}{
			banexg.ParamPositionSide: tc.pos, banexg.ParamMarginMode: "isolated", banexg.ParamReduceOnly: tc.trade == "close",
		}); err != nil {
			t.Fatalf("hedge %v: %v", tc, err)
		}
		expectBody(t, c.last(), map[string]string{"tradeSide": tc.trade, "side": tc.apiSide, "marginMode": "isolated", "orderType": "market"}, "reduceOnly", "force", "price")
	}

	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "buy", 0.01, 0, map[string]interface{}{
		banexg.ParamPositionSide: "long", banexg.ParamReduceOnly: true,
	}); err == nil {
		t.Fatal("reduceOnly on the opening side must fail")
	}

	// inverse contract uses its own productType and margin coin
	if _, err := exg.CreateOrder("BTC/USD:BTC", banexg.OdTypeLimit, "buy", 3, 40000.3, nil); err != nil {
		t.Fatalf("inverse: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"symbol": "BTCUSD", "productType": "coin-futures", "marginCoin": "BTC", "price": "40000.5", "size": "3"})
}

func TestCreateOrderUsesRememberedMarginMode(t *testing.T) {
	var c captured
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		orderServer(t, &c, `{"symbol":"BTCUSDT","marginMode":"isolated"}`)(w, r)
	}, MethodMixPostSetMarginMod, MethodMixPostPlaceOrder)
	seedMarkets(exg)
	if _, err := exg.SetMarginMode("BTC/USDT", "isolated", nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("spot margin mode must be unsupported: %v", err)
	}
	if _, err := exg.SetMarginMode("BTC/USDT:USDT", "weird", nil); err == nil {
		t.Fatalf("invalid mode must fail")
	}
	res, err := exg.SetMarginMode("BTC/USDT:USDT", "isolated", nil)
	if err != nil || res["marginMode"] != "isolated" {
		t.Fatalf("set margin mode: %v %v", err, res)
	}
	expectBody(t, c.last(), map[string]string{"symbol": "BTCUSDT", "productType": "usdt-futures", "marginCoin": "USDT", "marginMode": "isolated"})
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "buy", 0.01, 0, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"marginMode": "isolated"})
}

func TestCreateOrderPlanAndTpsl(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"orderId":"3003","clientOid":""}`),
		MethodMixPostPlanOrder, MethodMixPostTpslOrder, MethodSpotPostPlanOrder)
	seedMarkets(exg)
	// entry trigger order
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, "buy", 0.01, 45000, map[string]interface{}{banexg.ParamTriggerPrice: 45100.0})
	if err != nil || od.ID != "algo:3003" || od.TriggerPrice != 45100 {
		t.Fatalf("plan order: %v %+v", err, od)
	}
	expectBody(t, c.last(), map[string]string{"planType": "normal_plan", "triggerPrice": "45100", "triggerType": "mark_price", "price": "45000", "size": "0.01", "marginMode": "crossed"}, "force")
	if c.paths[0] != "mix/order/place-plan-order" {
		t.Fatalf("path %s", c.paths[0])
	}
	// stop loss of a long position (one-way): closing order is a sell, holdSide is buy
	od, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "sell", 0.01, 0, map[string]interface{}{banexg.ParamStopLossPrice: 44000.0})
	if err != nil || od.ID != "algo:3003" || od.StopLossPrice != 44000 {
		t.Fatalf("stop loss: %v %+v", err, od)
	}
	expectBody(t, c.last(), map[string]string{"planType": "loss_plan", "triggerPrice": "44000", "holdSide": "buy", "size": "0.01", "marginCoin": "USDT"},
		"side", "orderType", "marginMode", "price", "executePrice")
	if c.paths[1] != "mix/order/place-tpsl-order" {
		t.Fatalf("path %s", c.paths[1])
	}
	// take profit of a short hedge position closing the whole position
	_, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, "buy", 0, 40000, map[string]interface{}{
		banexg.ParamTakeProfitPrice: 40000.0, banexg.ParamPositionSide: "short", banexg.ParamClosePosition: true, "triggerType": "fill_price"})
	if err != nil {
		t.Fatalf("take profit: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"planType": "pos_profit", "holdSide": "short", "triggerType": "fill_price", "executePrice": "40000"}, "size")
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "sell", 0.01, 0, map[string]interface{}{
		banexg.ParamStopLossPrice: 1.0, banexg.ParamTakeProfitPrice: 2.0}); err == nil {
		t.Fatalf("both sl and tp must be rejected")
	}
	// spot trigger order goes to the spot plan endpoint
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, "sell", 0.5, 50000, map[string]interface{}{banexg.ParamTriggerPrice: 49000.0}); err != nil {
		t.Fatalf("spot plan: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"planType": "amount", "triggerPrice": "49000", "executePrice": "50000", "size": "0.5"}, "price", "force")
	if c.paths[len(c.paths)-1] != "spot/trade/place-plan-order" {
		t.Fatalf("path %s", c.paths[len(c.paths)-1])
	}
}

func TestCancelAndEditOrder(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"orderId":"4004","clientOid":"n1","success":"success"}`),
		MethodMixPostCancelOrder, MethodSpotPostCancelOrder, MethodMixPostModifyOrder, MethodSpotPostCancelReplace, MethodMixPostCancelPlan)
	seedMarkets(exg)
	od, err := exg.CancelOrder("4004", "BTC/USDT:USDT", nil)
	if err != nil || od.Status != banexg.OdStatusCanceled || od.ID != "4004" {
		t.Fatalf("cancel mix: %v %+v", err, od)
	}
	expectBody(t, c.last(), map[string]string{"orderId": "4004", "symbol": "BTCUSDT", "productType": "usdt-futures", "marginCoin": "USDT"})
	if _, err := exg.CancelOrder("", "BTC/USDT", map[string]interface{}{banexg.ParamClientOrderId: "cid9"}); err != nil {
		t.Fatalf("cancel spot by client id: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"clientOid": "cid9", "symbol": "BTCUSDT"}, "orderId", "productType")
	if _, err := exg.CancelOrder("", "BTC/USDT", nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("cancel without id: %v", err)
	}
	// plan order
	od, err = exg.CancelOrder("algo:77", "BTC/USDT:USDT", map[string]interface{}{"planType": "profit_loss"})
	if err != nil || od.ID != "algo:77" {
		t.Fatalf("cancel plan: %v %+v", err, od)
	}
	body := c.last()
	list, _ := body["orderIdList"].([]interface{})
	if len(list) != 1 || list[0].(map[string]interface{})["orderId"] != "77" || body["planType"] != "profit_loss" {
		t.Fatalf("cancel plan body: %v", body)
	}

	// edit
	od, err = exg.EditOrder("BTC/USDT:USDT", "4004", "buy", 0.02, 45000.04, nil)
	if err != nil || od.ID != "4004" || od.ClientOrderID != "n1" {
		t.Fatalf("edit mix: %v %+v", err, od)
	}
	body = c.last()
	expectBody(t, body, map[string]string{"orderId": "4004", "newSize": "0.02", "newPrice": "45000", "productType": "usdt-futures"})
	if id, _ := body["newClientOid"].(string); len(id) < 8 {
		t.Fatalf("modify-order requires newClientOid: %v", body)
	}
	if _, err := exg.EditOrder("BTC/USDT", "5", "buy", 1, 100, nil); err != nil {
		t.Fatalf("edit spot: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"orderId": "5", "size": "1", "price": "100", "symbol": "BTCUSDT"})
	if c.paths[len(c.paths)-1] != "spot/trade/cancel-replace-order" {
		t.Fatalf("path %s", c.paths[len(c.paths)-1])
	}
	if _, err := exg.EditOrder("BTC/USDT:USDT", "algo:5", "buy", 1, 100, nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("plan edit must be unsupported: %v", err)
	}
}

func TestPlaceOrderApiError(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"code":"40786","msg":"Duplicate clientOid","requestTime":1,"data":null}`))
	}, MethodMixPostPlaceOrder)
	seedMarkets(exg)
	_, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "buy", 0.01, 0, nil)
	if err == nil || err.Code != errs.CodeDuplicateRequest {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestFetchOrderMix(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"symbol":"BTCUSDT","size":"0.5","orderId":"9","clientOid":"cc","baseVolume":"0.2","fee":"-0.0072","price":"46000","priceAvg":"45990.5","state":"partially_filled","side":"buy","force":"post_only","posSide":"long","marginCoin":"USDT","quoteVolume":"9198.1","orderType":"limit","reduceOnly":"YES","cTime":"1700000000000","uTime":"1700000001000"}`), MethodMixGetOrderDetail)
	seedMarkets(exg)
	od, err := exg.FetchOrder("BTC/USDT:USDT", "9", nil)
	if err != nil {
		t.Fatalf("fetch order: %v", err)
	}
	expectBody(t, c.last(), map[string]string{"orderId": "9", "symbol": "BTCUSDT", "productType": "usdt-futures"})
	if od.Symbol != "BTC/USDT:USDT" || od.Status != banexg.OdStatusPartFilled || od.Amount != 0.5 || od.Filled != 0.2 || od.Remaining != 0.3 ||
		od.Price != 46000 || od.Average != 45990.5 || od.Type != banexg.OdTypeLimit || !od.PostOnly || !od.ReduceOnly ||
		od.PositionSide != "long" || od.Timestamp != 1700000000000 || od.LastUpdateTimestamp != 1700000001000 || od.Cost != 9198.1 {
		t.Fatalf("parsed order: %+v", od)
	}
	if od.Fee == nil || od.Fee.Cost != 0.0072 || od.Fee.Currency != "USDT" {
		t.Fatalf("parsed fee: %+v", od.Fee)
	}
}

func TestFetchOrderSpotMarketBuy(t *testing.T) {
	exg := newMockBitget(t, orderServer(t, &captured{}, `[{"symbol":"BTCUSDT","orderId":"8","clientOid":"s8","price":"0","size":"100","orderType":"market","side":"buy","status":"filled","priceAvg":"50000","baseVolume":"0.002","quoteVolume":"100","feeDetail":"{\"newFees\":{\"c\":0,\"d\":0,\"deduction\":false,\"r\":-0.000002,\"t\":-0.000002,\"totalDeductionFee\":0},\"BTC\":{\"feeCoinCode\":\"BTC\",\"totalFee\":-0.000002}}","cTime":"1700000000000","uTime":"1700000002000"}]`), MethodSpotGetOrderInfo)
	seedMarkets(exg)
	od, err := exg.FetchOrder("BTC/USDT", "8", nil)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	// size of a spot market buy is the quote amount
	if od.Status != banexg.OdStatusFilled || od.Type != banexg.OdTypeMarket || od.Cost != 100 || od.Amount != 0.002 || od.Filled != 0.002 || od.Average != 50000 || od.Remaining != 0 {
		t.Fatalf("spot market buy: %+v", od)
	}
	if od.Fee == nil || od.Fee.Currency != "BTC" || od.Fee.Cost != 0.000002 {
		t.Fatalf("spot fee: %+v", od.Fee)
	}
}

func TestFetchOpenOrdersAndHistory(t *testing.T) {
	var c captured
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		data := `{"entrustedList":[{"symbol":"BTCUSDT","size":"1","orderId":"1","clientOid":"a","price":"45000","status":"live","side":"buy","force":"gtc","posSide":"net","orderType":"limit","reduceOnly":"NO","cTime":"1700000000000","uTime":"1700000000000"}],"endId":"1"}`
		if strings.Contains(r.URL.Path, "spot") {
			data = `[{"symbol":"BTCUSDT","orderId":"2","priceAvg":"44000","size":"0.1","orderType":"limit","side":"sell","status":"live","baseVolume":"0","cTime":"1700000000000","uTime":"1700000000000"}]`
		}
		orderServer(t, &c, data)(w, r)
	}, MethodMixGetOrdersPending, MethodMixGetOrdersHistory, MethodSpotGetUnfilled, MethodSpotGetHistoryOrders)
	seedMarkets(exg)
	orders, err := exg.FetchOpenOrders("BTC/USDT:USDT", 0, 0, nil)
	if err != nil || len(orders) != 1 || orders[0].ID != "1" || orders[0].Status != banexg.OdStatusOpen || orders[0].PositionSide != banexg.PosSideBoth {
		t.Fatalf("mix open orders: %v %+v", err, orders)
	}
	expectBody(t, c.last(), map[string]string{"symbol": "BTCUSDT", "productType": "usdt-futures", "limit": "100"})
	orders, err = exg.FetchOpenOrders("BTC/USDT", 0, 0, nil)
	if err != nil || len(orders) != 1 || orders[0].Price != 44000 || orders[0].Side != "sell" || orders[0].Symbol != "BTC/USDT" {
		t.Fatalf("spot open orders: %v %+v", err, orders)
	}
	if c.paths[len(c.paths)-1] != "spot/trade/unfilled-orders" {
		t.Fatalf("path %s", c.paths[len(c.paths)-1])
	}
	orders, err = exg.FetchOrders("BTC/USDT:USDT", 1700000000000, 20, map[string]interface{}{banexg.ParamUntil: int64(1700001000000)})
	if err != nil || len(orders) != 1 {
		t.Fatalf("history: %v %+v", err, orders)
	}
	expectBody(t, c.last(), map[string]string{"startTime": "1700000000000", "endTime": "1700001000000", "limit": "20"})
}

func TestFetchOpenOrdersFullSnapshotCoversPlanOrders(t *testing.T) {
	var c captured
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "plan") {
			orderServer(t, &c, `{"entrustedList":[{"symbol":"BTCUSDT","size":"1","orderId":"p1","planType":"loss_plan","triggerPrice":"44000","planStatus":"live","side":"sell","orderType":"market","cTime":"1700000000000","uTime":"1700000000000"}]}`)(w, r)
			return
		}
		orderServer(t, &c, `{"entrustedList":[{"symbol":"BTCUSDT","size":"1","orderId":"r1","status":"live","side":"buy","orderType":"limit","price":"1"}]}`)(w, r)
	}, MethodMixGetOrdersPending, MethodMixGetPlanPending)
	seedMarkets(exg)
	orders, err := exg.FetchOpenOrders("BTC/USDT:USDT", 0, 0, map[string]interface{}{banexg.ParamFullSnapshot: true})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	ids := map[string]*banexg.Order{}
	for _, od := range orders {
		ids[od.ID] = od
	}
	if ids["r1"] == nil || ids["algo:p1"] == nil || ids["algo:p1"].StopLossPrice != 44000 || ids["algo:p1"].TriggerPrice != 44000 {
		t.Fatalf("snapshot orders: %+v", ids)
	}
	seenPlanTypes := map[string]bool{}
	for i, p := range c.paths {
		if strings.Contains(p, "plan") {
			seenPlanTypes[c.reqs[i]["planType"].(string)] = true
		}
	}
	if !seenPlanTypes["normal_plan"] || !seenPlanTypes["profit_loss"] || !seenPlanTypes["track_plan"] {
		t.Fatalf("all plan types must be queried: %v", seenPlanTypes)
	}
}

func TestFetchPlanOrderByID(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		data := `{"entrustedList":[]}`
		if strings.Contains(r.URL.Path, "history") && r.URL.Query().Get("planType") == "normal_plan" {
			data = `{"entrustedList":[{"symbol":"BTCUSDT","size":"1","orderId":"p9","planType":"normal_plan","triggerPrice":"45000","planStatus":"executed","side":"buy","orderType":"market"}]}`
		}
		_, _ = w.Write([]byte(ok(data)))
	}, MethodMixGetPlanPending, MethodMixGetPlanHistory)
	seedMarkets(exg)
	od, err := exg.FetchOrder("BTC/USDT:USDT", "algo:p9", nil)
	if err != nil || od.ID != "algo:p9" || od.Status != banexg.OdStatusFilled || od.TriggerPrice != 45000 {
		t.Fatalf("plan order: %v %+v", err, od)
	}
	if _, err := exg.FetchOrder("BTC/USDT:USDT", "algo:none", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing plan order: %v", err)
	}
}

// hedge-mode orders report the position direction as side; parseOrder converts it back to the trade direction.
func TestParseOrderHedgeSide(t *testing.T) {
	exg, _ := New(nil)
	seedMarkets(exg)
	for _, tc := range []struct {
		side, pos, trade, want string
		reduce                 bool
	}{
		{"buy", "long", "open", "buy", false}, {"buy", "long", "close", "sell", true},
		{"sell", "short", "open", "sell", false}, {"sell", "short", "close", "buy", true},
	} {
		o := &Order{Symbol: "BTCUSDT", Side: tc.side, PosSide: tc.pos, TradeSide: tc.trade, State: "live", Size: "1"}
		od := exg.parseOrder(o, nil, banexg.MarketLinear, false)
		if od.Side != tc.want || od.ReduceOnly != tc.reduce || od.PositionSide != tc.pos {
			t.Fatalf("%+v: got side=%s reduce=%v", tc, od.Side, od.ReduceOnly)
		}
	}
	// one-way orders keep the reported side
	od := exg.parseOrder(&Order{Symbol: "BTCUSDT", Side: "sell", PosSide: "net", State: "live"}, nil, banexg.MarketLinear, false)
	if od.Side != "sell" {
		t.Fatalf("one-way side: %s", od.Side)
	}
}
