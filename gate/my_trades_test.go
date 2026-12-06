package gate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

func rows(n int, tpl string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf(tpl, i+1)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func countReqs(reqs *[]recorded, method, path string) (n int) {
	for _, r := range *reqs {
		if r.Method == method && strings.HasSuffix(r.Path, path) {
			n++
		}
	}
	return
}

func TestFetchMyTradesFutures(t *testing.T) {
	exg, reqs := stubServer(t, map[string][2]interface{}{
		"GET /futures/usdt/my_trades_timerange": {200, `[
		 {"trade_id":"12","create_time":1700000002.5,"contract":"BTC_USDT","order_id":"77","size":-3,"price":"60000","role":"maker","text":"t-abc","fee":"0.18"},
		 {"trade_id":"11","create_time":1700000001,"contract":"BTC_USDT","order_id":"77","size":2,"price":"59900","role":"taker","fee":"0"}]`},
		"GET /futures/usdt/my_trades": {200, `[{"id":5,"create_time":1700000009,"contract":"BTC_USDT","order_id":"8","size":1,"price":"1","role":"taker"}]`},
	})
	res, err := exg.FetchMyTrades("BTC/USDT:USDT", 1700000000000, 0, map[string]interface{}{banexg.ParamUntil: int64(1700001000000)})
	if err != nil || len(res) != 2 {
		t.Fatalf("trades %v %v", res, err)
	}
	q := lastReq(reqs, "GET", "/futures/usdt/my_trades_timerange").Query
	for _, want := range []string{"contract=BTC_USDT", "from=1700000000", "to=1700001000", "limit=100", "offset=0"} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %s lacks %s", q, want)
		}
	}
	a, b := res[0], res[1]
	if a.ID != "11" || a.Side != "buy" || a.Amount != 0.0002 || a.Maker || a.Fee != nil || a.Symbol != "BTC/USDT:USDT" || a.Timestamp != 1700000001000 {
		t.Fatalf("buy fill %+v", a)
	}
	if b.ID != "12" || b.Side != "sell" || !b.Maker || b.Fee.Cost != 0.18 || b.Fee.Currency != "USDT" || b.Filled != 0.0005 ||
		b.ClientID != "t-abc" || b.Order != "77" || b.Timestamp != 1700000002500 {
		t.Fatalf("sell fill %+v fee %+v", b, b.Fee)
	}
	// no time range: plain my_trades without symbol (all contracts)
	if res, err = exg.FetchMyTrades("", 0, 10, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear}); err != nil || len(res) != 1 || res[0].ID != "5" {
		t.Fatalf("plain %v %v", res, err)
	}
	if q := lastReq(reqs, "GET", "/futures/usdt/my_trades").Query; strings.Contains(q, "contract") || !strings.Contains(q, "limit=10") {
		t.Fatalf("plain query %s", q)
	}
}

func TestFetchMyTradesSpotPaging(t *testing.T) {
	exg, reqs := stubServer(t, map[string][2]interface{}{
		"GET /spot/my_trades": {200, rows(100, `{"id":"%d","create_time_ms":"1700000000123.456","currency_pair":"BTC_USDT","side":"buy","role":"taker","amount":"0.5","price":"100","order_id":"3","fee":"0.001","fee_currency":"BTC"}`)},
		"GET /account/detail": {200, `{"user_id":1,"key":{"mode":1}}`},
	})
	res, err := exg.FetchMyTrades("BTC/USDT", 0, 250, nil)
	if err != nil || len(res) != 250 || countReqs(reqs, "GET", "/spot/my_trades") != 3 {
		t.Fatalf("n=%d reqs=%d err=%v", len(res), countReqs(reqs, "GET", "/spot/my_trades"), err)
	}
	if q := lastReq(reqs, "GET", "/spot/my_trades").Query; !strings.Contains(q, "page=3") || !strings.Contains(q, "currency_pair=BTC_USDT") {
		t.Fatalf("query %s", q)
	}
	f := res[0]
	if f.Symbol != "BTC/USDT" || f.Side != "buy" || f.Cost != 50 || f.Fee.Currency != "BTC" || f.Timestamp != 1700000000123 || f.Filled != 0.5 {
		t.Fatalf("spot fill %+v", f)
	}
}

func TestSpotFetchOrdersPaging(t *testing.T) {
	od := `{"id":"%d","currency_pair":"BTC_USDT","type":"limit","side":"buy","amount":"1","price":"1","status":"closed","left":"0"}`
	exg, reqs := stubServer(t, map[string][2]interface{}{
		"GET /spot/orders":    {200, rows(100, od)},
		"GET /account/detail": {200, `{"user_id":1,"key":{"mode":1}}`},
	})
	res, err := exg.FetchOrders("BTC/USDT", 1700000000000, 150, nil)
	if err != nil || len(res) != 150 || countReqs(reqs, "GET", "/spot/orders") != 2 {
		t.Fatalf("n=%d reqs=%d err=%v", len(res), countReqs(reqs, "GET", "/spot/orders"), err)
	}
	if q := lastReq(reqs, "GET", "/spot/orders").Query; !strings.Contains(q, "page=2") || !strings.Contains(q, "from=1700000000") {
		t.Fatalf("query %s", q)
	}
}

func TestSpotOpenOrdersPaging(t *testing.T) {
	group := `[{"currency_pair":"BTC_USDT","orders":` + rows(100, `{"id":"%d","currency_pair":"BTC_USDT","type":"limit","side":"buy","amount":"1","price":"1","status":"open","left":"1"}`) + `}]`
	exg, reqs := stubServer(t, map[string][2]interface{}{
		"GET /spot/open_orders": {200, group},
		"GET /account/detail":   {200, `{"user_id":1,"key":{"mode":1}}`},
	})
	res, err := exg.FetchOpenOrders("", 0, 150, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || len(res) != 200 || countReqs(reqs, "GET", "/spot/open_orders") != 2 {
		t.Fatalf("n=%d reqs=%d err=%v", len(res), countReqs(reqs, "GET", "/spot/open_orders"), err)
	}
}
