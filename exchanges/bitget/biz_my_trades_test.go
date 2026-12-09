package bitget

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

func TestFetchMyTradesMixHedge(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"fillList":[
	 {"tradeId":"12","symbol":"BTCUSDT","orderId":"9","price":"60000","baseVolume":"0.02","side":"buy","tradeSide":"close","tradeScope":"maker","cTime":"1700000000200",
	  "feeDetail":[{"deduction":"no","feeCoin":"USDT","totalDeductionFee":"0","totalFee":"-0.24"}]},
	 {"tradeId":"11","symbol":"BTCUSDT","orderId":"9","price":"59900","baseVolume":"0.01","side":"buy","tradeSide":"open","tradeScope":"taker","cTime":"1700000000100","feeDetail":[]}],"endId":"11"}`),
		MethodMixGetFills)
	seedMarkets(exg)
	res, err := exg.FetchMyTrades("BTC/USDT:USDT", 1700000000000, 0, map[string]interface{}{banexg.ParamUntil: int64(1700001000000)})
	if err != nil || len(res) != 2 {
		t.Fatalf("fills %v %v", res, err)
	}
	expectBody(t, c.last(), map[string]string{"symbol": "BTCUSDT", "productType": "usdt-futures", "startTime": "1700000000000", "endTime": "1700001000000", "limit": "100"}, "idLessThan")
	if c.paths[0] != "mix/order/fills" {
		t.Fatalf("path %s", c.paths[0])
	}
	a, b := res[0], res[1] // ascending: the open fill first
	if a.ID != "11" || a.Side != "buy" || a.PosSide != "long" || a.ReduceOnly || a.Maker || a.Fee != nil || a.Symbol != "BTC/USDT:USDT" {
		t.Fatalf("open fill %+v", a)
	}
	// hedge close of a long: buy-reported side is the position direction, the trade is a sell
	if b.ID != "12" || b.Side != "sell" || b.PosSide != "long" || !b.ReduceOnly || !b.Maker || b.Fee.Cost != 0.24 || b.Fee.Currency != "USDT" ||
		b.Filled != 0.03 || b.Cost != 1200 || b.Timestamp != 1700000000200 {
		t.Fatalf("close fill %+v fee %+v", b, b.Fee)
	}
}

func TestFetchMyTradesSpotPagingAndWindows(t *testing.T) {
	var c captured
	page := func(from, n int) string {
		var rows []string
		for i := 0; i < n; i++ {
			id := from - i
			rows = append(rows, fmt.Sprintf(`{"tradeId":"%d","symbol":"BTCUSDT","orderId":"1","orderType":"market","side":"buy","priceAvg":"100","size":"1","amount":"100","tradeScope":"taker","cTime":"%d","feeDetail":{"feeCoin":"BTC","totalFee":"-0.001"}}`, id, 1700000000000+id))
		}
		return "[" + strings.Join(rows, ",") + "]"
	}
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		data := page(5, 3)
		if r.URL.Query().Get("idLessThan") == "" {
			data = page(200, 100)
		} else if r.URL.Query().Get("idLessThan") == "101" {
			data = page(100, 100)
		}
		orderServer(t, &c, data)(w, r)
	}, MethodSpotGetFills)
	seedMarkets(exg)
	const day = int64(24 * 3600 * 1000)
	since := int64(1700000000000)
	res, err := exg.FetchMyTrades("BTC/USDT", since, 0, map[string]interface{}{banexg.ParamUntil: since + 100*day})
	if err != nil {
		t.Fatal(err)
	}
	// two windows (89d + 11d); first window pages 100 + 100 + short page
	if len(c.reqs) < 4 || c.paths[0] != "spot/trade/fills" {
		t.Fatalf("reqs %d %v", len(c.reqs), c.paths)
	}
	if c.reqs[1]["idLessThan"] != "101" || c.reqs[0]["endTime"] != strconv.FormatInt(since+89*day, 10) {
		t.Fatalf("paging %v %v", c.reqs[0], c.reqs[1])
	}
	last := c.reqs[len(c.reqs)-1]
	if last["startTime"] != strconv.FormatInt(since+89*day, 10) || last["endTime"] != strconv.FormatInt(since+100*day, 10) {
		t.Fatalf("second window %v", last)
	}
	for i := 1; i < len(res); i++ {
		if res[i].Timestamp < res[i-1].Timestamp {
			t.Fatal("not ascending")
		}
	}
	f := res[0]
	if f.Symbol != "BTC/USDT" || f.Type != banexg.OdTypeMarket || f.PosSide != banexg.PosSideBoth || f.Fee.Cost != 0.001 || f.Fee.Currency != "BTC" || f.Price != 100 {
		t.Fatalf("spot fill %+v", f)
	}
	// without since the newest fills are returned, newest `limit` kept
	res, err = exg.FetchMyTrades("BTC/USDT", 0, 5, nil)
	if err != nil || len(res) != 5 || res[4].ID != "200" {
		t.Fatalf("latest %v %v", res, err)
	}
}
