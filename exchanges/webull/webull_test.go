package webull

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var testdata = banexgtest.Fixture

type recorded = banexgtest.Req

type handler func(r *banexgtest.Req) (int, string)

func fixed(status int, body string) handler {
	return func(*banexgtest.Req) (int, string) { return status, body }
}

// stubServer serves the instrument lists and records every request; extra maps "METHOD path" to a handler.
func stubServer(t *testing.T, extra map[string]handler, opts map[string]interface{}) (*Webull, *[]recorded) {
	t.Helper()
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		status, out := 404, `{"error_code":"NO_STUB","message":"no stub"}`
		key := r.Method + " " + r.Path
		if h, ok := extra[key]; ok {
			status, out = h(r)
		} else if key == "GET /trading/instruments/stocks/profiles/list" {
			q, _ := url.ParseQuery(r.Query)
			switch {
			case q.Get("category") == CatHKStock:
				status, out = 200, testdata(t, "instruments_hk.json")
			case q.Get("pagination_key") == "page2":
				status, out = 200, testdata(t, "instruments_us2.json")
			default:
				status, out = 200, testdata(t, "instruments_us.json")
			}
		} else if key == "GET /trading/accounts/list" {
			status, out = 200, testdata(t, "accounts.json")
		}
		return banexgtest.Reply{status, out}
	})
	options := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptProxy: "no",
		banexg.OptExchanges: []string{"XNYS", "XHKG"}}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostApi] = srv.URL
	exg.RateLimit = 1
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func last(reqs *[]recorded) recorded { return (*reqs)[len(*reqs)-1] }

func TestMarketParsing(t *testing.T) {
	exg, _ := stubServer(t, nil, nil)
	if len(exg.Markets) != 4 {
		t.Fatalf("markets: %d", len(exg.Markets)) // pagination: page 2 is loaded too
	}
	aapl, err := exg.GetMarket("AAPL.US")
	if err != nil {
		t.Fatal(err)
	}
	if aapl.ID != "AAPL" || aapl.Base != "AAPL" || aapl.Quote != "USD" || aapl.ExgReal != "XNAS" || aapl.Asset != banexg.AssetStock ||
		!aapl.Spot || !aapl.Active || aapl.TimeZone != "America/New_York" || aapl.Sessions[0].Start != 570 || aapl.Sessions[0].End != 960 ||
		aapl.Info.Map()["category"] != CatUSStock {
		t.Fatalf("aapl: %+v", aapl)
	}
	if aapl.Stock == nil || aapl.Stock.LotSize != 1 || !aapl.Stock.Fractional {
		t.Fatalf("aapl stock: %+v", aapl.Stock)
	}
	spy, _ := exg.GetMarket("SPY.US")
	if spy.Stock.Fractional {
		t.Fatal("SPY is not fractionable")
	}
	if spy.Asset != banexg.AssetETF || spy.ExgReal != "ARCX" || spy.Info.Map()["category"] != CatUSETF {
		t.Fatalf("spy: %+v", spy)
	}
	if zz, _ := exg.GetMarket("ZZZZ.US"); zz.Active || zz.ExgReal != "OTCM" {
		t.Fatalf("inactive: %+v", zz)
	}
	tc, err := exg.GetMarket("0700.HK")
	if err != nil || tc.ID != "00700" || tc.Quote != "HKD" || tc.ExgReal != "XHKG" || tc.Precision.Amount != 1 ||
		tc.Limits.Amount.Min != 100 || tc.Stock.LotSize != 100 || tc.Rules == nil || tc.Rules.MinBuyQty != 100 || tc.Rules.BuyQtyStep != 100 || tc.Stock.Fractional || len(tc.Sessions) != 2 || tc.TimeZone != "Asia/Hong_Kong" {
		t.Fatalf("0700.HK: %v %+v", err, tc)
	}
	if tc.NameIn(banexg.LangEn) != "TENCENT" {
		t.Fatalf("0700.HK names: %v", tc.Names)
	}
	parts, err := exg.PriceSymbolParts("0700.HK")
	if err != nil || parts != [4]string{"0700", "HKD", "HKD", ""} {
		t.Fatalf("price symbol: %v %v", err, parts)
	}
}

func TestMarketsBySymbols(t *testing.T) {
	_, reqs := stubServer(t, nil, map[string]interface{}{banexg.OptSymbols: []string{"0700.HK", "AAPL.US"}})
	got := map[string]string{}
	for _, r := range *reqs {
		if r.Path == "/trading/instruments/stocks/profiles/list" {
			got[strings.Split(strings.Split(r.Query, "category=")[1], "&")[0]] = r.Query
		}
	}
	if !strings.Contains(got[CatHKStock], "symbols=00700") || !strings.Contains(got[CatUSStock], "symbols=AAPL") {
		t.Fatalf("symbol queries: %v", got)
	}
}

func TestSignedRequestHeaders(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{"GET /market-data/stocks/snapshots/list": fixed(200, testdata(t, "snapshots.json"))},
		map[string]interface{}{banexg.OptToken: "tok"})
	if _, err := exg.FetchTicker("AAPL.US", nil); err != nil {
		t.Fatal(err)
	}
	r := last(reqs)
	for _, h := range []string{"x-app-key", "x-timestamp", "x-signature", "x-signature-nonce"} {
		if r.Header.Get(h) == "" {
			t.Fatalf("missing header %s: %v", h, r.Header)
		}
	}
	if r.Header.Get("x-signature-algorithm") != "HMAC-SHA256" || r.Header.Get("x-signature-version") != "1.0" ||
		r.Header.Get("x-version") != "v3" || r.Header.Get("x-access-token") != "tok" || r.Header.Get("x-app-key") != "key" {
		t.Fatalf("headers: %v", r.Header)
	}
	if r.Query != "category=US_STOCK&symbols=AAPL" {
		t.Fatalf("query: %s", r.Query)
	}
}

func TestTickerAndBook(t *testing.T) {
	exg, _ := stubServer(t, map[string]handler{
		"GET /market-data/stocks/snapshots/list": fixed(200, testdata(t, "snapshots.json")),
		"GET /market-data/stocks/depths/list":    fixed(200, testdata(t, "depth.json")),
	}, nil)
	tk, err := exg.FetchTicker("AAPL.US", nil)
	if err != nil || tk.Symbol != "AAPL.US" || tk.Last != 185.5 || tk.Bid != 185.49 || tk.AskVolume != 200 || tk.TimeStamp != 1710849600000 ||
		tk.PreviousClose != 184 || tk.Change != 1.5 || tk.BaseVolume != 52340000 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	ob, err := exg.FetchOrderBook("AAPL.US", 2, nil)
	if err != nil || ob.TimeStamp != 1710849600123 {
		t.Fatalf("book: %v %+v", err, ob)
	}
	ob.Asks.Lock.Lock()
	defer ob.Asks.Lock.Unlock()
	ob.Bids.Lock.Lock()
	defer ob.Bids.Lock.Unlock()
	if ob.Asks.Price[0] != 185.51 || ob.Asks.Size[0] != 5 || ob.Bids.Price[0] != 185.49 || ob.Bids.Size[0] != 3 {
		t.Fatalf("book sides: asks %v bids %v", ob.Asks.Price, ob.Bids.Price)
	}
}

func TestOHLCVPagingAndAdjust(t *testing.T) {
	calls := 0
	exg, reqs := stubServer(t, map[string]handler{"POST /market-data/stocks/bars/list": func(r *banexgtest.Req) (int, string) {
		calls++
		if calls == 1 {
			return 200, testdata(t, "bars1.json")
		}
		return 200, testdata(t, "bars2.json")
	}}, nil)
	// since set: page backwards until the oldest bar reaches since (count 1200 never fills, so one page per call
	// would stop; force paging with a full page by asking a tiny window through the limit-less path)
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	// limit 3: first page returns 2 bars (count=3 -> short page) so it stops
	if len(ks) != 2 || ks[0].Time >= ks[1].Time || ks[1].Close != 3.5 || ks[0].Volume != 200 {
		t.Fatalf("klines: %+v", ks)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(last(reqs).Body), &body)
	if body["timespan"] != "D" || body["category"] != "US_STOCK" || body["count"].(float64) != 3 || body["symbols"].([]interface{})[0] != "AAPL" {
		t.Fatalf("body: %v", body)
	}
	if ks[0].Time != 1709510400000 { // 2024-03-04T00:00:00Z
		t.Fatalf("time: %d", ks[0].Time)
	}
	// adjust rules
	for _, c := range []struct{ tf, adj string }{{"1d", banexg.AdjNone}, {"1d", banexg.AdjPost}, {"1m", banexg.AdjPre}} {
		if _, err := exg.FetchOHLCV("AAPL.US", c.tf, 0, 1, map[string]interface{}{banexg.ParamAdjust: c.adj}); err == nil || err.Code != errs.CodeNotSupport {
			t.Fatalf("%s %q: %v", c.tf, c.adj, err)
		}
	}
	if _, err := exg.FetchOHLCV("AAPL.US", "3m", 0, 1, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("timeframe: %v", err)
	}
}

// barsPage builds a bars response with n daily bars ending (inclusive) at day `end` counted in days from the epoch.
func barsPage(end, n int) string {
	var rows []string
	for d := end; d > end-n; d-- {
		ts := time.Unix(int64(d)*86400, 0).UTC().Format("2006-01-02T15:04:05.000+0000")
		rows = append(rows, `{"time":"`+ts+`","open":"1","close":"2","high":"3","low":"0.5","volume":"10"}`)
	}
	return `{"result":[{"symbol":"AAPL","result":[` + strings.Join(rows, ",") + `]}]}`
}

func TestOHLCVBackwardPaging(t *testing.T) {
	calls := 0
	exg, reqs := stubServer(t, map[string]handler{"POST /market-data/stocks/bars/list": func(r *banexgtest.Req) (int, string) {
		calls++
		if calls == 1 {
			return 200, barsPage(20000, 1200) // newest page: full
		}
		return 200, barsPage(20000-1200+1, 101) // overlaps the oldest bar of page one by one bar
	}}, nil)
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 1300, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ends []interface{}
	for _, r := range *reqs {
		if r.Path == "/market-data/stocks/bars/list" {
			var m map[string]interface{}
			_ = json.Unmarshal([]byte(r.Body), &m)
			ends = append(ends, m["end_time"])
		}
	}
	if len(ks) != 1300 || len(ends) != 2 || ends[0] != nil {
		t.Fatalf("klines %d, end_time values %v", len(ks), ends)
	}
	oldestPage1 := int64(20000-1199) * 86400000
	if ends[1] != float64(oldestPage1-1) {
		t.Fatalf("second page end_time %v, want %d", ends[1], oldestPage1-1)
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time <= ks[i-1].Time {
			t.Fatalf("not ascending at %d", i)
		}
	}
	if ks[len(ks)-1].Time != int64(20000)*86400000 {
		t.Fatalf("last bar %d", ks[len(ks)-1].Time)
	}
}

func TestOrderBodyAndAck(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		"POST /trading/orders/place": fixed(200, `{"client_order_id":"c1","order_id":"o1"}`),
	}, nil)
	od, err := exg.CreateOrder("AAPL.US", banexg.OdTypeLimit, banexg.OdSideBuy, 10, 180.123, map[string]interface{}{
		banexg.ParamClientOrderId: "c1", banexg.ParamSession: banexg.OrdSessionExt})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "c1" || od.Status != banexg.OdStatusOpen || od.Price != 180.12 || od.Amount != 10 || od.Info.Map()["order_id"] != "o1" || od.Symbol != "AAPL.US" {
		t.Fatalf("order: %+v", od)
	}
	r := last(reqs)
	var body struct {
		AccountID string                   `json:"account_id"`
		NewOrders []map[string]interface{} `json:"new_orders"`
	}
	if err := json.Unmarshal([]byte(r.Body), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"client_order_id": "c1", "combo_type": "NORMAL", "symbol": "AAPL", "instrument_type": "EQUITY", "market": "US",
		"order_type": "LIMIT", "side": "BUY", "time_in_force": "DAY", "entrust_type": "QTY", "quantity": "10", "limit_price": "180.12",
		"support_trading_session": "ALL"}
	if body.AccountID != "ACC123" || len(body.NewOrders) != 1 {
		t.Fatalf("body: %s", r.Body)
	}
	for k, v := range want {
		if body.NewOrders[0][k] != v {
			t.Fatalf("%s=%v want %s in %s", k, body.NewOrders[0][k], v, r.Body)
		}
	}
	// the account list is queried once and cached; margin account preferred over the futures one
	if _, err = exg.CreateOrder("AAPL.US", banexg.OdTypeMarket, banexg.OdSideSell, 1, 0, nil); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, q := range *reqs {
		if q.Path == "/trading/accounts/list" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("account list calls: %d", n)
	}
}

func TestOrderRules(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{"POST /trading/orders/place": fixed(200, `{"client_order_id":"c","order_id":"o"}`)}, nil)
	if _, err := exg.CreateOrder("AAPL.US", "market", "buy", 1, 0, nil); err != nil { // resolves and caches the account
		t.Fatal(err)
	}
	n := len(*reqs)
	for name, c := range map[string]struct {
		sym, typ string
		amt, px  float64
		params   map[string]interface{}
	}{
		"hk plain limit":     {"0700.HK", "limit", 100, 380, nil},
		"hk off lot":         {"0700.HK", "enhanced_limit", 150, 380, nil},
		"fraction on limit":  {"AAPL.US", "limit", 0.5, 180, nil},
		"fraction non-frac":  {"SPY.US", "market", 0.5, 0, nil},
		"limit no price":     {"AAPL.US", "limit", 1, 0, nil},
		"unknown type":       {"AAPL.US", "iceberg", 1, 1, nil},
		"cid too long":       {"AAPL.US", "market", 1, 0, map[string]interface{}{banexg.ParamClientOrderId: strings.Repeat("x", 33)}},
		"post only":          {"AAPL.US", "limit", 1, 1, map[string]interface{}{banexg.ParamPostOnly: true}},
		"trail both missing": {"AAPL.US", "trailing_stop_market", 1, 0, nil},
		"ioc":                {"AAPL.US", "limit", 1, 1, map[string]interface{}{banexg.ParamTimeInForce: "IOC"}},
		"hk session":         {"0700.HK", "enhanced_limit", 100, 380, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt}},
		"stop loss price":    {"AAPL.US", "limit", 1, 1, map[string]interface{}{banexg.ParamStopLossPrice: 1.0}},
		"gtd without date":   {"AAPL.US", "limit", 1, 1, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}},
	} {
		if _, err := exg.CreateOrder(c.sym, c.typ, "buy", c.amt, c.px, c.params); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
	if len(*reqs) != n {
		t.Fatalf("rejected orders must not reach the API: %d requests", len(*reqs)-n)
	}
	// HK enhanced limit on a lot multiple, trailing percent as a ratio, cash amount order
	if _, err := exg.CreateOrder("0700.HK", "enhanced_limit", "buy", 200, 380.5, nil); err != nil {
		t.Fatal(err)
	}
	var b struct {
		NewOrders []map[string]interface{} `json:"new_orders"`
	}
	b.NewOrders = nil
	_ = json.Unmarshal([]byte(last(reqs).Body), &b)
	if it := b.NewOrders[0]; it["market"] != "HK" || it["symbol"] != "00700" || it["order_type"] != "ENHANCED_LIMIT" || it["quantity"] != "200" || it["support_trading_session"] != nil {
		t.Fatalf("hk item: %v", it)
	}
	if _, err := exg.CreateOrder("AAPL.US", "trailing_stop_market", "sell", 1, 0, map[string]interface{}{banexg.ParamCallbackRate: 0.7}); err != nil {
		t.Fatal(err)
	}
	b.NewOrders = nil
	_ = json.Unmarshal([]byte(last(reqs).Body), &b)
	if it := b.NewOrders[0]; it["trailing_type"] != "PERCENTAGE" || it["trailing_stop_step"] != "0.007" || it["order_type"] != "TRAILING_STOP_LOSS" {
		t.Fatalf("trailing item: %v", it)
	}
	// GTD: the expire date is the date of the ms in the market zone (2026-12-31 22:00 UTC is 17:00 in New York); night session
	if _, err := exg.CreateOrder("AAPL.US", "trailing_stop_market", "sell", 1, 0, map[string]interface{}{banexg.ParamTrailingDistance: 1.5,
		banexg.ParamGoodTillDate: int64(1798754400000), banexg.ParamSession: banexg.OrdSessionNight}); err != nil {
		t.Fatal(err)
	}
	b.NewOrders = nil
	_ = json.Unmarshal([]byte(last(reqs).Body), &b)
	if it := b.NewOrders[0]; it["trailing_type"] != "AMOUNT" || it["trailing_stop_step"] != "1.5" || it["time_in_force"] != "GTD" ||
		it["expire_date"] != "2026-12-31" || it["support_trading_session"] != "NIGHT" {
		t.Fatalf("gtd item: %v", it)
	}
	if _, err := exg.CreateOrder("AAPL.US", "market", "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 500.0, "no_party_ids": 1}); err != nil {
		t.Fatal(err)
	}
	b.NewOrders = nil
	_ = json.Unmarshal([]byte(last(reqs).Body), &b)
	if it := b.NewOrders[0]; it["entrust_type"] != "AMOUNT" || it["total_cash_amount"] != "500" || it["quantity"] != nil || it["no_party_ids"] == nil {
		t.Fatalf("amount item: %v", it)
	}
}

func TestOrderQueries(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		"GET /trading/orders/get":              fixed(200, testdata(t, "order_detail.json")),
		"GET /trading/orders/open-orders/list": fixed(200, testdata(t, "open_orders.json")),
		"POST /trading/orders/cancel":          fixed(200, `{"client_order_id":"co1"}`),
		"POST /trading/orders/replace":         fixed(200, `{"client_order_id":"co1"}`),
	}, nil)
	od, err := exg.FetchOrder("AAPL.US", "co1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "co1" || od.Status != banexg.OdStatusPartFilled || od.Type != banexg.OdTypeLimit || od.Side != "buy" || od.Amount != 10 ||
		od.Filled != 4 || od.Remaining != 6 || od.Average != 180.25 || od.Cost != 721 || od.Price != 180.5 || od.Symbol != "AAPL.US" ||
		od.Timestamp != 1709649060123 || od.Info.Map()["client_order_id"] != "co1" {
		t.Fatalf("order: %+v", od)
	}
	if q := last(reqs).Query; q != "account_id=ACC123&client_order_id=co1" {
		t.Fatalf("query: %s", q)
	}
	open, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(open) != 1 || open[0].Symbol != "0700.HK" || open[0].Type != "enhanced_limit" || open[0].Status != banexg.OdStatusOpen || open[0].TimeInForce != "GTC" {
		t.Fatalf("open: %v %+v", err, open)
	}
	if c, err := exg.CancelOrder("co1", "AAPL.US", nil); err != nil || c.Status != banexg.OdStatusCanceling {
		t.Fatalf("cancel: %v %+v", err, c)
	}
	if string(last(reqs).Body) != `{"account_id":"ACC123","client_order_id":"co1"}` {
		t.Fatalf("cancel body: %s", last(reqs).Body)
	}
	// edit: the price key follows the old order type (limit order -> limit_price)
	if _, err = exg.EditOrder("AAPL.US", "co1", "buy", 12, 181, nil); err != nil {
		t.Fatal(err)
	}
	if string(last(reqs).Body) != `{"account_id":"ACC123","modify_orders":[{"client_order_id":"co1","limit_price":"181","quantity":"12"}]}` {
		t.Fatalf("edit body: %s", last(reqs).Body)
	}
}

func TestAccount(t *testing.T) {
	exg, _ := stubServer(t, map[string]handler{
		"GET /trading/assets/balances/get":   fixed(200, testdata(t, "balance.json")),
		"GET /trading/assets/positions/list": fixed(200, testdata(t, "positions.json")),
	}, map[string]interface{}{banexg.OptUID: "MYACC"})
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Total["USD"] != 10500.5 || bal.Free["USD"] != 5000.25 || bal.Used["USD"] != 5500.25 || bal.Assets["USD"].BuyingPower != 20000 || bal.Assets["USD"].Equity != 10500.5 {
		t.Fatalf("balance: %v %+v", err, bal)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 2 {
		t.Fatalf("positions: %v %v", err, pos)
	}
	if p := pos[0]; p.Symbol != "AAPL.US" || p.Side != "long" || p.Contracts != 10 || p.EntryPrice != 150 || p.Percentage != 23.67 || p.Currency != "USD" {
		t.Fatalf("pos0: %+v", p)
	}
	if p := pos[1]; p.Symbol != "0700.HK" || p.Side != "short" || p.Contracts != 100 || p.Notional != 39000 || p.Currency != "HKD" {
		t.Fatalf("pos1: %+v", p)
	}
}

func TestErrorMapping(t *testing.T) {
	exg, _ := stubServer(t, map[string]handler{
		"GET /trading/orders/get":                fixed(417, `{"error_code":"OPENAPI_PARAM_ERR","message":"Order not present."}`),
		"POST /trading/orders/cancel":            fixed(500, `{"error_code":"SYSTEM_ERROR","message":"x"}`),
		"POST /trading/orders/place":             fixed(417, `{"error_code":"OPENAPI_DAY_BUYING_POWER_INSUFFICIENT","message":"no power"}`),
		"GET /market-data/stocks/snapshots/list": fixed(403, `{"error_code":"MARKET_DATA_NOT_SUBSCRIBED","message":"Insufficient permission, please subscribe to STOCK QUOTES."}`),
		"GET /trading/assets/balances/get":       fixed(401, `{"error_code":"UNAUTHORIZED","message":"Header x-signature is invalid."}`),
	}, nil)
	check := func(name string, err *errs.Error, code int) {
		t.Helper()
		if err == nil || err.Code != code {
			t.Fatalf("%s: want code %d, got %v", name, code, err)
		}
	}
	_, err := exg.FetchOrder("AAPL.US", "zz", nil)
	check("not present", err, errs.CodeOrderNotFound)
	_, err = exg.CancelOrder("zz", "AAPL.US", nil)
	check("risky 500", err, errs.CodeExecutionUnknown)
	_, err = exg.CreateOrder("AAPL.US", "market", "buy", 1, 0, nil)
	check("buying power", err, errs.CodeInsufficientFunds)
	_, err = exg.FetchTicker("AAPL.US", nil)
	check("no data permission", err, errs.CodeForbidden)
	_, err = exg.FetchBalance(nil)
	check("401", err, errs.CodeAccKeyError)
	check("417 on place", mapApiError(exg.Apis[MethodPostOrder], 417, `{"error_code":"X","message":"Invalid something"}`), errs.CodeOrderRejected)
}

func TestSiteHosts(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptSite: SiteHK, banexg.OptEnv: "test", banexg.OptProxy: "no"})
	if err != nil || exg.GetHost(HostApi) != "https://api.sandbox.webull.hk" {
		t.Fatalf("hk sandbox: %v %s", err, exg.GetHost(HostApi))
	}
	if exg, err = New(map[string]interface{}{banexg.OptSite: SiteHK, banexg.OptProxy: "no"}); err != nil || exg.GetHost(HostApi) != "https://api.webull.hk" ||
		exg.MarketsKey != "US_STOCK,HK_STOCK" {
		t.Fatalf("hk prod: %v", err)
	}
	if exg, err = New(map[string]interface{}{banexg.OptProxy: "no"}); err != nil || exg.GetHost(HostApi) != "https://api.webull.com" {
		t.Fatalf("us prod: %v", err)
	}
}

func TestSymbolMapping(t *testing.T) {
	for _, c := range []struct{ cat, id, want string }{
		{CatUSStock, "AAPL", "AAPL.US"}, {CatUSStock, "BRK.B", "BRK.B.US"}, {CatHKStock, "00700", "0700.HK"},
		{CatHKStock, "00005", "0005.HK"}, {CatHKStock, "09988", "9988.HK"}, {CatCNStock, "600519", "600519.SH"}, {CatCNStock, "000001", "000001.SZ"},
	} {
		if got := stdSymbol(c.cat, c.id); got != c.want {
			t.Fatalf("%s %s: %s want %s", c.cat, c.id, got, c.want)
		}
	}
	if marketCode("600519.SH") != "CN" || marketCode("BRK.B.US") != "US" || marketCode("0700.HK") != "HK" {
		t.Fatal("marketCode")
	}
	if parseTime("2024-03-04T00:00:00.000+0000") != 1709510400000 || parseTime("2024-03-04T00:00:00Z") != 1709510400000 || parseTime("") != 0 {
		t.Fatal("parseTime")
	}
}

func TestCategoriesAndBarSessions(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptExchanges: []string{"XHKG", "XSHG"},
		banexg.OptAssets: []string{banexg.AssetStock, banexg.AssetETF}})
	if err != nil || exg.MarketsKey != "HK_STOCK,HK_ETF,CN_STOCK" {
		t.Fatalf("categories: %v %s", err, exg.MarketsKey)
	}
	if _, err = New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptExchanges: []string{"XLON"}}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("unknown exchange: %v", err)
	}
	stub, reqs := stubServer(t, map[string]handler{"POST /market-data/stocks/bars/list": fixed(200, `{"result":[]}`)}, nil)
	if _, err = stub.FetchOHLCV("AAPL.US", "1m", 0, 5, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt}); err != nil {
		t.Fatal(err)
	}
	if body := last(reqs).Body; !strings.Contains(body, `"trading_sessions":"PRE,RTH,ATH"`) {
		t.Fatalf("sessions: %s", body)
	}
}

func TestInstrumentBoard(t *testing.T) {
	star := parseInstrument(&Instrument{Symbol: "688981", LotSize: 200, Currency: "CNH"}, nil, "CN_STOCK")
	if star.Symbol != "688981.SH" || star.Stock.Board != banexg.BoardSTAR {
		t.Fatalf("%s board %q", star.Symbol, star.Stock.Board)
	}
	if us := parseInstrument(&Instrument{Symbol: "AAPL", ExchangeCode: "NSQ"}, nil, CatUSStock); us.Stock.Board != "" || us.Rules != nil {
		t.Fatalf("no board, no rules reported by the list: %+v", us.Stock)
	}
}
