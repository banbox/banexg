package binance

import (
	"net/http"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// coin-margined orders and fills carry the quote face value (contracts x ContractSize) as Cost, not cumBase
func TestInverseCostIsFaceValue(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {})
	m := &banexg.Market{ID: "BTCUSD_PERP", Symbol: "BTC/USD:BTC", Type: banexg.MarketInverse, Inverse: true, Swap: true, Contract: true, Settle: "BTC", ContractSize: 100}
	e.Markets["BTC/USD:BTC"] = m
	e.MarketsById = banexg.MarketArrMap{"BTCUSD_PERP": {m}}
	body := `[{"orderId":1,"symbol":"BTCUSD_PERP","pair":"BTCUSD","status":"FILLED","type":"LIMIT","side":"BUY","executedQty":"3","origQty":"3","price":"60000","avgPrice":"60000","cumBase":"0.005","time":1,"updateTime":2}]`
	ods, err := e.parseInverseOrders(func(string) string { return m.Symbol }, &banexg.HttpRes{Content: body})
	if err != nil || len(ods) != 1 || ods[0].Cost != 300 || ods[0].Average != 60000 || ods[0].Filled != 3 {
		t.Fatalf("%+v %v", ods, err)
	}
	od, err := e.parseInverseOrder(func(string) string { return m.Symbol }, &banexg.HttpRes{Content: body[1 : len(body)-1]})
	if err != nil || od.Cost != 300 {
		t.Fatalf("%+v %v", od, err)
	}
	tr := banexg.FillCost(m, 2, 61000)
	if tr != 200 {
		t.Fatalf("fill cost %v", tr)
	}
}

func TestInverseWsMyTradeCost(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {})
	m := &banexg.Market{ID: "BTCUSD_PERP", Symbol: "BTC/USD:BTC", Type: banexg.MarketInverse, Inverse: true, Swap: true, Contract: true, Settle: "BTC", ContractSize: 100}
	e.Markets["BTC/USD:BTC"] = m
	e.MarketsById = banexg.MarketArrMap{"BTCUSD_PERP": {m}}
	client := &banexg.WsClient{MarketType: banexg.MarketInverse}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("mytrades"), func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, map[string]interface{}{})
	e.handleOrderUpdate(client, map[string]string{"s": "BTCUSD_PERP", "S": "BUY", "o": "LIMIT", "X": "FILLED", "L": "60000", "l": "2", "z": "2", "i": "1", "t": "9", "ap": "60000"})
	var tr *banexg.MyTrade
	select {
	case tr = <-out:
	case <-time.After(2 * time.Second):
		t.Fatal("no trade pushed")
	}
	if tr.Amount != 2 || tr.Price != 60000 || tr.Cost != 200 {
		t.Fatalf("%+v", tr.Trade)
	}
}
