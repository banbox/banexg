package binance

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

// The response examples of the official eapi documentation (2026-12); numbers arrive as strings, fee as a number
// on creation, and the cancel response names the creation time createDate.
// https://developers.binance.com/docs/derivatives/options-trading/trade/New-Order
// https://developers.binance.com/docs/derivatives/options-trading/trade/Cancel-Option-Order
// https://developers.binance.com/docs/derivatives/options-trading/trade/Query-Single-Order
// https://developers.binance.com/docs/derivatives/options-trading/trade/Query-Current-Open-Option-Orders
// https://developers.binance.com/docs/derivatives/options-trading/trade/Query-Option-Order-History
const (
	optionNewRsp = `{"orderId":4611875134427365000,"symbol":"BTC-270101-57500-C","price":"100","quantity":"1",
"executedQty":"0","fee":0,"side":"BUY","type":"LIMIT","timeInForce":"GTC","reduceOnly":false,"postOnly":false,
"createTime":1592465880683,"updateTime":1566818724722,"status":"NEW","avgPrice":"0","source":"API",
"clientOrderId":"c1","priceScale":2,"quantityScale":2,"optionSide":"CALL","quoteAsset":"USDT","mmp":false,
"selfTradePreventionMode":"EXPIRE_MAKER"}`
	optionCancelRsp = `{"orderId":4611875134427365000,"symbol":"BTC-270101-57500-C","price":"100","quantity":"1",
"executedQty":"0","side":"BUY","type":"LIMIT","timeInForce":"GTC","reduceOnly":false,"createDate":1592465880683,
"updateTime":1566818724722,"status":"ACCEPTED","avgPrice":"0","source":"API","clientOrderId":"c1","priceScale":4,
"quantityScale":4,"optionSide":"CALL","quoteAsset":"USDT","mmp":false,"selfTradePreventionMode":"EXPIRE_MAKER"}`
	optionListRsp = `[{"orderId":4611875134427365000,"symbol":"BTC-270101-57500-C","price":"100","quantity":"1",
"executedQty":"0","side":"BUY","type":"LIMIT","timeInForce":"GTC","reduceOnly":false,"createTime":1592465880683,
"updateTime":1592465880683,"status":"NEW","avgPrice":"0","clientOrderId":"c1","priceScale":2,"quantityScale":2,
"optionSide":"CALL","quoteAsset":"USDT","mmp":false}]`
)

func checkOptionOrder(t *testing.T, name string, od *banexg.Order, err *errs.Error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if od.ID != "4611875134427365000" || od.ClientOrderID != "c1" || od.Amount != 1 || od.Price != 100 ||
		od.Timestamp != 1592465880683 || od.Symbol != qaOption || od.Fee == nil || od.Fee.Cost != 0 {
		t.Fatalf("%s: %+v fee %+v", name, od, od.Fee)
	}
}

func TestOptionOrderResponsesDecode(t *testing.T) {
	e, _ := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		switch {
		case r.Method == "DELETE":
			return banexgtest.OK(optionCancelRsp)
		case r.Method == "GET" && (r.Path == "/openOrders" || r.Path == "/historyOrders"):
			return banexgtest.OK(optionListRsp)
		}
		return banexgtest.OK(optionNewRsp)
	})
	od, err := e.CreateOrder(qaOption, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, nil)
	checkOptionOrder(t, "create", od, err)
	od, err = e.FetchOrder(qaOption, "4611875134427365000", nil)
	checkOptionOrder(t, "query", od, err)
	od, err = e.CancelOrder("4611875134427365000", qaOption, nil)
	checkOptionOrder(t, "cancel", od, err)
	for name, fetch := range map[string]func() ([]*banexg.Order, *errs.Error){
		"open":    func() ([]*banexg.Order, *errs.Error) { return e.FetchOpenOrders(qaOption, 0, 0, nil) },
		"history": func() ([]*banexg.Order, *errs.Error) { return e.FetchOrders(qaOption, 0, 0, nil) },
	} {
		list, err := fetch()
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: %d %v", name, len(list), err)
		}
		checkOptionOrder(t, name, list[0], nil)
	}
}

// An accepted order whose answer cannot be read is never a plain failure.
func TestCreateOrderUnreadableAnswerIsUnknown(t *testing.T) {
	for _, symbol := range []string{qaOption, "BTC/USD:BTC"} {
		for name, body := range map[string]string{"wrong type": `{"orderId":"x","quantity":{}}`, "html": `<html>ok</html>`,
			"no order": `{}`, "empty": ``} {
			e, stub := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply { return banexgtest.OK(body) })
			e.Markets["BTC/USD:BTC"].Info = banexg.NewInfo([]byte(`{"orderTypes":["LIMIT"]}`))
			e.Markets["BTC/USD:BTC"].Precision = e.Markets[qaOption].Precision
			_, err := e.CreateOrder(symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100,
				map[string]interface{}{banexg.ParamClientOrderId: "c1"})
			info, ok := banexg.UnknownOrderOf(err)
			if !ok || info.ClientOrderID != "c1" || len(stub.Reqs()) != 1 {
				t.Fatalf("%s %s: %v (sent %d)", symbol, name, err, len(stub.Reqs()))
			}
		}
	}
	// a refusal the venue states keeps its code
	e, _ := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.Reply{Status: 400, Body: `{"code":-2019,"msg":"Margin is insufficient."}`}
	})
	_, err := e.CreateOrder(qaOption, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, nil)
	if _, ok := banexg.UnknownOrderOf(err); ok || err == nil {
		t.Fatalf("refusal: %v", err)
	}
}
