package gate

import (
	"fmt"
	"math"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// The order row and the fills follow the examples of the "Get a single futures order" and "My trades" documentation
// (order rows carry the fee rates tkfr/mkfr only). Not verified against a real account.
func TestCompleteFutOrderSumsFillFees(t *testing.T) {
	const order = `{"id":15675394,"contract":"BTC_USDT","create_time":1546569968,"size":100,"left":0,"price":"100.123","fill_price":"100.123","status":"finished","finish_as":"filled","finish_time":1546569969,"tif":"gtc","tkfr":"0.00075","mkfr":"-0.00025","text":"t-1"}`
	const fill = `{"id":%d,"create_time":1546569968.5,"contract":"BTC_USDT","order_id":"15675394","size":%d,"price":"100.123","role":"taker","text":"t-1","fee":"%s","point_fee":"0"}`
	exg, log := stubServer(t, banexgtest.Routes{
		"GET /futures/usdt/orders/15675394": banexgtest.OK(order),
		"GET /futures/usdt/my_trades":       banexgtest.OK("[" + fmt.Sprintf(fill, 1, 40, "0.0003") + "," + fmt.Sprintf(fill, 2, 60, "0.00045") + "]"),
	})
	od, err := exg.FetchOrder("BTC/USDT:USDT", "15675394", nil)
	if err != nil || od.Fee != nil {
		t.Fatalf("plain query: %+v %v", od, err)
	}
	od, err = exg.FetchOrder("BTC/USDT:USDT", "15675394", map[string]interface{}{banexg.ParamCompleteOrder: true})
	if err != nil {
		t.Fatal(err)
	}
	// 100 contracts of 0.0001 BTC
	if od.Fee == nil || od.Fee.Cost != 0.00075 || od.Fee.Currency != "USDT" || len(od.Trades) != 2 || od.Trades[0].Amount != 0.004 || od.Filled != 0.01 {
		t.Fatalf("order: %+v fee %+v", od, od.Fee)
	}
	last := (*log)[len(*log)-1]
	if q, _ := url.ParseQuery(last.Query); q.Get("order") != "15675394" || q.Get("contract") != "BTC_USDT" {
		t.Fatalf("fills query: %s", last.Query)
	}
}

// The push carries the fields of the futures.orders documentation; not verified against a real account.
func TestFutOrderPushFee(t *testing.T) {
	exg, _ := stubServer(t, nil)
	client := &banexg.WsClient{MarketType: banexg.MarketLinear}
	out := make(chan *banexg.MyTrade, 2)
	exg.WsOutChans[client.Prefix("mytrades")] = out
	push := func(left int, fee string) {
		t.Helper()
		raw := fmt.Sprintf(`[{"id":93282759,"contract":"BTC_USDT","size":100,"left":%d,"fill_price":100.5,"status":"open","tif":"gtc","create_time_ms":1546569968000,"update_time":1546569969,"fee":%s,"point_fee":0}]`, left, fee)
		if err := exg.handleWsOrders(client, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	push(60, "0.0003")
	push(0, "0.00075")
	first, second := <-out, <-out
	if first.Fee == nil || first.Fee.Cost != 0.0003 || first.Fee.Currency != "USDT" || second.Fee == nil || math.Abs(second.Fee.Cost-0.00045) > 1e-12 {
		t.Fatalf("fees: %+v %+v", first.Fee, second.Fee)
	}
}
