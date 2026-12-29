package binance

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// The responses follow the examples of the COIN-M "Query Order" and "Account Trade List" documentation (the order is
// filled here). Not verified against a real account.
func TestCompleteInverseOrderSumsUserTradeCommissions(t *testing.T) {
	const orderRsp = `{"avgPrice":"8800","clientOrderId":"abc","cumBase":"0.02272727","executedQty":"2","orderId":28,"origQty":"2","origType":"LIMIT","price":"8800","reduceOnly":false,"side":"SELL","positionSide":"BOTH","status":"FILLED","symbol":"BTCUSD_200626","pair":"BTCUSD","time":1590743483000,"timeInForce":"GTC","type":"LIMIT","updateTime":1590743483600}`
	const trade = `{"symbol":"BTCUSD_200626","id":%d,"orderId":28,"pair":"BTCUSD","side":"SELL","price":"8800","qty":"1","realizedPnl":"0","marginAsset":"BTC","baseQty":"0.01136364","quoteQty":"0","commission":"0.00000454","commissionAsset":"BTC","time":1590743483586,"positionSide":"BOTH","buyer":false,"maker":false}`
	var paths []string
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/order") {
			fmt.Fprint(w, orderRsp)
			return
		}
		if r.URL.Query().Get("orderId") != "28" || r.URL.Query().Get("symbol") != "BTCUSD_200626" {
			t.Errorf("missing execution order filter: %s", r.URL)
		}
		fmt.Fprintf(w, "["+trade+","+trade+"]", 6, 7)
	})
	e.MarketType = banexg.MarketInverse
	e.Hosts.Prod[HostDApiPrivate] = e.Hosts.Prod[HostFApiPrivate] + "/dapi"
	e.Markets["BTC/USD:BTC"] = &banexg.Market{ID: "BTCUSD_200626", Symbol: "BTC/USD:BTC", Type: banexg.MarketInverse, Inverse: true, Swap: true, Contract: true, Settle: "BTC", ContractSize: 100}

	order, err := e.FetchOrder("BTC/USD:BTC", "28", map[string]interface{}{banexg.ParamCompleteOrder: true})
	if err != nil {
		t.Fatal(err)
	}
	if order.Fee == nil || order.Fee.Currency != "BTC" || order.Fee.Cost != 0.00000908 || order.Fee.QuoteCost != 0.079904 {
		t.Fatalf("fee: %+v", order.Fee)
	}
	if order.Filled != 2 || order.Cost != 200 || order.Average != 8800 || order.Status != banexg.OdStatusFilled || len(order.Trades) != 2 {
		t.Fatalf("snapshot: %+v", order)
	}
	if tr := order.Trades[0]; tr.Cost != 100 || tr.Fee.Cost != 0.00000454 || tr.Fee.Currency != "BTC" {
		t.Fatalf("trade: %+v", tr)
	}
	if len(paths) != 2 || !strings.HasPrefix(paths[1], "/dapi/") || !strings.HasSuffix(paths[1], "/userTrades") {
		t.Fatalf("paths: %v", paths)
	}

	// the plain query reports no fee, as for USD-M
	if order, err = e.FetchOrder("BTC/USD:BTC", "28", nil); err != nil || order.Fee != nil || order.Cost != 200 {
		t.Fatalf("plain query: %+v %v", order, err)
	}
}
