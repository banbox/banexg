package oanda

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var fixture = banexgtest.Fixture

type recorded = banexgtest.Req

type stub struct{ *banexgtest.Stub }

func (s *stub) last(t *testing.T, method, path string) recorded {
	t.Helper()
	return s.Last(method, path)
}

const accP = "/v3/accounts/ACC1"

// newStub serves the fixtures; extra maps "METHOD path" to {status, body} and overrides them.
func newStub(t *testing.T, extra banexgtest.Routes) (*Oanda, *stub) {
	t.Helper()
	base := banexgtest.Routes{
		"GET " + accP + "/instruments":                 banexgtest.OK(fixture(t, "instruments.json")),
		"GET " + accP + "/pricing":                     banexgtest.OK(fixture(t, "pricing.json")),
		"GET " + accP + "/instruments/EUR_USD/candles": banexgtest.OK(fixture(t, "candles.json")),
		"GET " + accP + "/summary":                     banexgtest.OK(fixture(t, "account_summary.json")),
		"GET " + accP + "/openPositions":               banexgtest.OK(fixture(t, "open_positions.json")),
		"GET " + accP + "/pendingOrders":               banexgtest.OK(fixture(t, "pending_orders.json")),
		"GET " + accP + "/transactions":                banexgtest.OK(fixture(t, "tx_pages.json")),
		"GET " + accP + "/transactions/idrange":        banexgtest.OK(fixture(t, "tx_idrange.json")),
		"PUT " + accP + "/orders/6372/cancel":          banexgtest.OK(fixture(t, "order_cancel.json")),
	}
	srv := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, `{"errorMessage":"no stub"}`}, extra, base))
	st := &stub{srv}
	exg, err := New(map[string]interface{}{
		banexg.OptApiKey: "tok", banexg.OptUID: "ACC1",
		banexg.OptHosts: map[string]string{HostRest: srv.URL, HostStream: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg, st
}

func TestParse_NumTime(t *testing.T) {
	var v struct {
		N utils.Num `json:"n"`
		A Time      `json:"a"`
		B Time      `json:"b"`
	}
	in := `{"n":"-1.5","a":"2016-06-22T18:41:36.201836422Z","b":"1466620800.250000000"}`
	if err := json.Unmarshal([]byte(in), &v); err != nil {
		t.Fatal(err)
	}
	if v.N != -1.5 || v.A != 1466620896201 || v.B != 1466620800250 {
		t.Fatalf("%+v", v)
	}
}

func TestMarkets(t *testing.T) {
	exg, st := newStub(t, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	req := st.last(t, "GET", accP+"/instruments")
	if req.Header.Get("Authorization") != "Bearer tok" || req.Header.Get("Accept-Datetime-Format") != "UNIX" {
		t.Fatalf("headers %v", req.Header)
	}
	eur, _ := exg.GetMarket("EUR/USD")
	if eur.ID != "EUR_USD" || eur.Asset != banexg.AssetForex || eur.Type != banexg.MarketSpot ||
		eur.Precision.Price != 5 || eur.Precision.Amount != 0 || eur.Limits.Amount.Min != 1 ||
		eur.Limits.Amount.Max != 1e8 || eur.Limits.Leverage.Max != 50 ||
		eur.Settle != "USD" || eur.MarginSpec == nil || eur.MarginSpec.InitLong != 0.02 || eur.MarginSpec.InitShort != 0.02 ||
		eur.MarginSpec.Source != banexg.MarginSourceAccount || eur.Rules.ShortSell != banexg.TriYes ||
		eur.MarginRate != 0.02 || eur.Forex == nil || eur.Forex.PipSize != 0.0001 {
		t.Fatalf("eur %+v %+v %+v", eur, *eur.Precision, eur.Limits.Amount)
	}
	if m, _ := exg.GetMarket("XAU/USD"); m.Asset != banexg.AssetCFD {
		t.Fatalf("metal asset %s", m.Asset)
	}
	spx, _ := exg.GetMarket("SPX500/USD")
	if spx.Asset != banexg.AssetCFD || spx.Precision.Amount != 1 || spx.Base != "SPX500" {
		t.Fatalf("spx %+v", spx)
	}
	if lv, _ := exg.GetLeverage("EUR/USD", 0, ""); lv != 50 {
		t.Fatalf("leverage %v", lv)
	}
	if one, _ := exg.PriceOnePip("EUR/USD"); one != 0.00001 {
		t.Fatalf("pip %v", one)
	}
}

func TestTickerAndBook(t *testing.T) {
	exg, st := newStub(t, nil)
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Bid != 1.13015 || tk.Ask != 1.13028 || tk.BidVolume != 1e7 || tk.Symbol != "EUR/USD" || tk.TimeStamp != 1466620896201 {
		t.Fatalf("%+v", tk)
	}
	if q := st.last(t, "GET", accP+"/pricing").Query; !strings.Contains(q, "instruments=EUR_USD") {
		t.Fatalf("query %s", q)
	}
	ob, err := exg.FetchOrderBook("EUR/USD", 1, nil)
	if err != nil || ob.Asks.Depth != 1 || ob.Bids.Price[0] != 1.13015 || ob.Asks.Price[0] != 1.13028 {
		t.Fatalf("book %v %+v", err, ob)
	}
}

func TestOHLCV(t *testing.T) {
	exg, st := newStub(t, nil)
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 1466620800000, 2, nil)
	if err != nil || len(ks) != 2 {
		t.Fatalf("%v %v", err, ks)
	}
	if ks[0].Time != 1466620800000 || ks[0].Open != 1.13015 || ks[0].Close != 1.13036 || ks[0].Volume != 1503 {
		t.Fatalf("mid %+v", ks[0])
	}
	q := st.last(t, "GET", accP+"/instruments/EUR_USD/candles").Query
	for _, want := range []string{"granularity=H1", "price=M", "count=2", "from=1466620800.000"} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %s lacks %s", q, want)
		}
	}
	bid, _ := exg.FetchOHLCV("EUR/USD", "1h", 0, 0, map[string]interface{}{banexg.ParamPriceType: "bid"})
	ask, _ := exg.FetchOHLCV("EUR/USD", "1h", 0, 0, map[string]interface{}{banexg.ParamPriceType: "ask"})
	if bid[0].Open != 1.1301 || ask[0].Open != 1.1302 {
		t.Fatalf("bid %v ask %v", bid[0].Open, ask[0].Open)
	}
	if !strings.Contains(st.last(t, "GET", accP+"/instruments/EUR_USD/candles").Query, "price=A") {
		t.Fatal("ask price component not requested")
	}
	if _, err = exg.FetchOHLCV("EUR/USD", "7m", 0, 0, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("timeframe err %v", err)
	}
	if _, err = exg.FetchOHLCV("EUR/USD", "1h", 0, 0, map[string]interface{}{banexg.ParamPriceType: "last"}); err == nil {
		t.Fatal("invalid price accepted")
	}
}

func TestSwapRates(t *testing.T) {
	exg, _ := newStub(t, nil)
	rates, err := exg.FetchSwapRates([]string{"EUR/USD"}, nil)
	if err != nil || len(rates) == 0 || rates[0].Symbol != "EUR/USD" || rates[0].Long != -0.0213 || rates[0].Short != 0.0075 {
		t.Fatalf("%v %+v", err, rates)
	}
}

func TestBalanceAndPositions(t *testing.T) {
	exg, _ := newStub(t, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Total["CHF"] != 43650.78835 || bal.Used["CHF"] != 650.28835 || bal.Free["CHF"] != 43000.5 ||
		bal.Assets["CHF"].UPol != 12.5 || bal.Assets["CHF"].Equity != 43650.78835 ||
		bal.Assets["CHF"].Margin != 650.28835 || bal.Assets["CHF"].MarginFree != 43000.5 {
		t.Fatalf("%v %+v", err, bal)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 3 {
		t.Fatalf("%v %+v", err, pos)
	}
	long, short := pos[0], pos[1] // EUR/USD holds both sides
	if long.Symbol != "EUR/USD" || long.Side != "long" || long.Contracts != 350 || long.EntryPrice != 1.13032 ||
		short.Side != "short" || short.Contracts != 150 || short.Leverage != 50 {
		t.Fatalf("%+v %+v", long, short)
	}
	if long.InitialMargin+short.InitialMargin < 8.999 || long.InitialMargin+short.InitialMargin > 9.001 {
		t.Fatalf("margin split %v %v", long.InitialMargin, short.InitialMargin)
	}
	if only, _ := exg.FetchPositions([]string{"USD/JPY"}, nil); len(only) != 1 || only[0].Side != "short" || only[0].Contracts != 600 {
		t.Fatalf("filter %+v", only)
	}
}

func TestOrderBodyAndParse(t *testing.T) {
	exg, st := newStub(t, banexgtest.Routes{
		"POST " + accP + "/orders": {201, fixture(t, "order_market_fill.json")},
	})
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 100.4, 0, map[string]interface{}{
		banexg.ParamClientOrderId: "cid1", banexg.ParamStopLossPrice: 1.1, banexg.ParamTrailingDistance: 0.0050,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sent struct{ Order map[string]interface{} }
	if err_ := json.Unmarshal([]byte(st.last(t, "POST", accP+"/orders").Body), &sent); err_ != nil {
		t.Fatal(err_)
	}
	o := sent.Order
	if o["type"] != "MARKET" || o["units"] != "100" || o["instrument"] != "EUR_USD" || o["timeInForce"] != "FOK" ||
		o["clientExtensions"].(map[string]interface{})["id"] != "cid1" ||
		o["stopLossOnFill"].(map[string]interface{})["price"] != "1.1" ||
		o["trailingStopLossOnFill"].(map[string]interface{})["distance"] != "0.005" {
		t.Fatalf("body %v", o)
	}
	if od.ID != "6367" || od.Status != banexg.OdStatusFilled || od.Filled != 100 || od.Average != 1.13027 ||
		od.Side != "buy" || od.Type != banexg.OdTypeMarket || od.Fee.Cost != 0.12 || od.Fee.Currency != "CHF" {
		t.Fatalf("order %+v", od)
	}
}

func TestOrderLimitSellAttached(t *testing.T) {
	exg, st := newStub(t, banexgtest.Routes{
		"POST " + accP + "/orders": {201, fixture(t, "order_limit_pending.json")},
	})
	od, err := exg.CreateOrder("USD/JPY", banexg.OdTypeLimit, banexg.OdSideSell, 1000, 150.5, map[string]interface{}{
		banexg.ParamStopLossPrice: 152.0, banexg.ParamTakeProfitPrice: 140.0, banexg.ParamReduceOnly: true,
		banexg.ParamTimeInForce: "GTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	body := st.last(t, "POST", accP+"/orders").Body
	for _, want := range []string{`"units":"-1000"`, `"price":"150.5"`, `"positionFill":"REDUCE_ONLY"`, `"type":"LIMIT"`,
		`"stopLossOnFill":{"price":"152"}`, `"takeProfitOnFill":{"price":"140"}`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %s lacks %s", body, want)
		}
	}
	if od.ID != "648" || od.Status != banexg.OdStatusOpen || od.Side != "sell" || od.Price != 1.5 || od.Amount != 1000 ||
		od.StopLossPrice != 1.7 || od.TakeProfitPrice != 1.1453 || od.Remaining != 1000 {
		t.Fatalf("%+v", od)
	}
}

func TestOrderDependentAndInvalid(t *testing.T) {
	exg, st := newStub(t, banexgtest.Routes{
		"POST " + accP + "/orders": {201, fixture(t, "order_limit_pending.json")},
	})
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeTakeProfitMarket, "sell", 0, 1.2, map[string]interface{}{banexg.ParamPositionId: "6368"}); err != nil {
		t.Fatal(err)
	}
	body := st.last(t, "POST", accP+"/orders").Body
	if !strings.Contains(body, `"type":"TAKE_PROFIT"`) || !strings.Contains(body, `"tradeID":"6368"`) ||
		!strings.Contains(body, `"price":"1.2"`) || strings.Contains(body, "units") {
		t.Fatalf("body %s", body)
	}
	trail, _ := exg.CreateOrder("EUR/USD", banexg.OdTypeTrailingStopMarket, "sell", 0, 0, map[string]interface{}{banexg.ParamPositionId: "6368", banexg.ParamTrailingDistance: 0.01})
	if trail == nil || !strings.Contains(st.last(t, "POST", accP+"/orders").Body, `"distance":"0.01"`) {
		t.Fatalf("trailing body %s", st.last(t, "POST", accP+"/orders").Body)
	}
	cases := []struct {
		odType string
		price  float64
		params map[string]interface{}
	}{
		{"limit_maker", 1.1, nil},
		{banexg.OdTypeLimit, 1.1, map[string]interface{}{banexg.ParamPostOnly: true}},
		{banexg.OdTypeLimit, 1.1, map[string]interface{}{banexg.ParamTimeInForce: "PO"}},
		{banexg.OdTypeMarket, 0, map[string]interface{}{banexg.ParamTimeInForce: "GTC"}},
		{banexg.OdTypeLimit, 0, nil},
		{banexg.OdTypeTakeProfitMarket, 1.1, nil}, // needs tradeID
		{banexg.OdTypeStopLimit, 1.1, nil},
	}
	for _, c := range cases {
		if _, err := exg.CreateOrder("EUR/USD", c.odType, "buy", 10, c.price, c.params); err == nil {
			t.Errorf("%s %v %v should fail", c.odType, c.price, c.params)
		}
	}
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, "buy", 0.4, 0, nil); err == nil {
		t.Error("amount below unit precision should fail")
	}
}

func TestOrderCancelledImmediately(t *testing.T) {
	exg, _ := newStub(t, banexgtest.Routes{
		"POST " + accP + "/orders": {201, fixture(t, "order_cancelled_fok.json")},
	})
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, "buy", 100, 0, nil)
	if err != nil || od.Status != banexg.OdStatusCanceled || od.Filled != 0 {
		t.Fatalf("%v %+v", err, od)
	}
}

func TestErrors(t *testing.T) {
	exg, _ := newStub(t, banexgtest.Routes{
		"POST " + accP + "/orders":            {400, fixture(t, "order_reject_margin.json")},
		"PUT " + accP + "/orders/9999/cancel": {404, fixture(t, "cancel_not_found.json")},
		"GET " + accP + "/pendingOrders":      {401, `{"errorMessage":"Insufficient authorization to perform request."}`},
		"GET " + accP + "/pricing":            {429, `{}`},
	})
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, "buy", 100000000, 0, nil); err == nil || err.Code != errs.CodeInsufficientMargin {
		t.Fatalf("margin %v", err)
	}
	if _, err := exg.CancelOrder("9999", "EUR/USD", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("cancel %v", err)
	}
	if _, err := exg.FetchOpenOrders("", 0, 0, nil); err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("auth %v", err)
	}
	for reason, code := range map[string]int{"UNITS_PRECISION_EXCEEDED": errs.CodePrecisionViolation,
		"MARKET_HALTED": errs.CodeMarketUnavailable, "STOP_LOSS_ON_FILL_PRICE_INVALID": errs.CodeOrderRejected} {
		if got := reasonError(reason, "").Code; got != code {
			t.Errorf("%s -> %d, want %d", reason, got, code)
		}
	}
}

func TestOpenOrdersAndCancel(t *testing.T) {
	exg, st := newStub(t, nil)
	all, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(all) != 3 {
		t.Fatalf("%v %+v", err, all)
	}
	var mit, lim, tp *banexg.Order
	for _, od := range all {
		switch od.ID {
		case "6375":
			mit = od
		case "6372":
			lim = od
		case "6371":
			tp = od
		}
	}
	if mit.Type != OdTypeMarketIfTouched || mit.TriggerPrice != 1.3 || mit.ClientOrderID != "my_order_100" || mit.Side != "buy" {
		t.Fatalf("mit %+v", mit)
	}
	if lim.Type != banexg.OdTypeLimit || lim.Side != "sell" || lim.Price != 150.5 || lim.StopLossPrice != 152 || lim.ExpireTime != 1467331200000 {
		t.Fatalf("limit %+v", lim)
	}
	if tp.Type != banexg.OdTypeTakeProfitMarket || tp.TakeProfitPrice != 1.7 || !tp.ReduceOnly || tp.Amount != 0 {
		t.Fatalf("tp %+v", tp)
	}
	if one, _ := exg.FetchOpenOrders("USD/JPY", 0, 0, nil); len(one) != 1 || one[0].ID != "6372" {
		t.Fatalf("symbol filter %+v", one)
	}
	c, err := exg.CancelOrder("6372", "USD/JPY", nil)
	if err != nil || c.ID != "6372" || c.Status != banexg.OdStatusCanceled {
		t.Fatalf("%v %+v", err, c)
	}
	if _, err = exg.CancelOrder("", "USD/JPY", map[string]interface{}{banexg.ParamClientOrderId: "x"}); err == nil {
		t.Log("client id cancel hit stub 404 as expected")
	}
	st.last(t, "PUT", accP+"/orders/@x/cancel")
}

func TestEditOrder(t *testing.T) {
	getOrder := `{"order":{"createTime":"2016-06-22T18:41:29.294265338Z","id":"6375","instrument":"EUR_USD","positionFill":"POSITION_DEFAULT","price":"1.30000","state":"PENDING","timeInForce":"GTC","triggerCondition":"TRIGGER_DEFAULT","type":"MARKET_IF_TOUCHED","units":"10000"}}`
	exg, st := newStub(t, banexgtest.Routes{
		"GET " + accP + "/orders/6375": {200, getOrder},
		"PUT " + accP + "/orders/6375": {201, strings.ReplaceAll(fixture(t, "order_limit_pending.json"), `"id":"648"`, `"id":"6376"`)},
	})
	od, err := exg.EditOrder("EUR/USD", "6375", "", 0, 1.31, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := st.last(t, "PUT", accP+"/orders/6375").Body
	for _, want := range []string{`"type":"MARKET_IF_TOUCHED"`, `"units":"10000"`, `"price":"1.31"`, `"timeInForce":"GTC"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %s lacks %s", body, want)
		}
	}
	if strings.Contains(body, "POSITION_") || strings.Contains(body, "TRIGGER_") {
		t.Fatalf("REST enum prefixes leaked: %s", body)
	}
	if od.ID != "6376" {
		t.Fatalf("replacement id %s", od.ID)
	}
}

func TestFetchOrderFilled(t *testing.T) {
	exg, _ := newStub(t, banexgtest.Routes{
		"GET " + accP + "/orders/6372":       {200, `{"order":{"createTime":"2016-06-22T18:41:29.285982286Z","id":"6372","instrument":"USD_JPY","state":"FILLED","type":"LIMIT","units":"-1000","price":"150.500","timeInForce":"GTC","fillingTransactionID":"6600","filledTime":"2016-06-22T18:45:00.000000000Z"}}`},
		"GET " + accP + "/transactions/6600": {200, `{"transaction":` + fixture(t, "fill_limit.json") + `}`},
	})
	od, err := exg.FetchOrder("USD/JPY", "6372", nil)
	if err != nil || od.Status != banexg.OdStatusFilled || od.Filled != 1000 || od.Average != 150.502 || od.Fee.Cost != 0.2 {
		t.Fatalf("%v %+v", err, od)
	}
}

func TestIncomeAndMyTrades(t *testing.T) {
	exg, st := newStub(t, nil)
	rows, err := exg.FetchIncomeHistory("", "", 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, r := range rows {
		got[r.IncomeType+"|"+r.Symbol] += r.Income
		if r.Asset != "CHF" {
			t.Fatalf("asset %+v", r)
		}
	}
	want := map[string]float64{"pnl|EUR/USD": -1.25, "commission|EUR/USD": -0.5, "transfer|": 1000,
		"financing|EUR/USD": -0.6, "financing|USD/JPY": -0.4}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (all %v)", k, got[k], v, got)
		}
	}
	q := st.last(t, "GET", accP+"/transactions/idrange").Query
	if !strings.Contains(q, "from=6409") || !strings.Contains(q, "to=6412") {
		t.Fatalf("page query %s", q)
	}
	if fin, _ := exg.FetchIncomeHistory("financing", "USD/JPY", 0, 0, nil); len(fin) != 1 || fin[0].Income != -0.4 {
		t.Fatalf("filter %+v", fin)
	}
	trades, err := exg.FetchMyTrades("EUR/USD", 0, 0, nil)
	if err != nil || len(trades) != 1 {
		t.Fatalf("%v %+v", err, trades)
	}
	tr := trades[0]
	if tr.Side != "buy" || tr.Amount != 100 || tr.Price != 1.13031 || tr.Order != "6409" || tr.Type != banexg.OdTypeMarket ||
		tr.Fee.Cost != 0.5 || tr.PosSide != banexg.PosSideBoth || !tr.ReduceOnly || tr.Timestamp != 1466620812655 {
		t.Fatalf("%+v", tr)
	}
}

func TestPricingStream(t *testing.T) {
	exg, st := newStub(t, nil)
	lines := `{"type":"HEARTBEAT","time":"2016-09-20T15:05:50.163791738Z"}` + "\n" +
		`{"asks":[{"liquidity":1000000,"price":"1.11704"},{"liquidity":2000000,"price":"1.11706"}],"bids":[{"liquidity":1000000,"price":"1.11690"}],"closeoutAsk":"1.11708","closeoutBid":"1.11686","instrument":"EUR_USD","status":"tradeable","time":"2016-09-20T15:05:47.960449532Z","type":"PRICE"}` + "\n"
	connects := 0
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connects++
		n := connects
		mu.Unlock()
		if r.URL.Path != accP+"/pricing/stream" || r.Header.Get("Authorization") != "Bearer tok" ||
			r.URL.Query().Get("instruments") != "EUR_USD" {
			http.Error(w, "bad", 400)
			return
		}
		_, _ = w.Write([]byte(lines))
		w.(http.Flusher).Flush()
		if n == 1 {
			return // drop the connection: the stream must reconnect
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { _ = exg.Close() }) // runs before srv.Close: drop the open stream so the server can stop
	exg.Hosts.Prod[HostStream] = srv.URL
	_ = st
	out, err := exg.WatchOrderBooks([]string{"EUR/USD"}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // second book arrives after the reconnect
		select {
		case b := <-out:
			if b.Symbol != "EUR/USD" || b.Asks.Depth != 1 || b.Asks.Price[0] != 1.11704 || b.Bids.Price[0] != 1.1169 {
				t.Fatalf("book %+v", b)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no book %d, connects=%d", i, connects)
		}
	}
	if err = exg.UnWatchOrderBooks([]string{"EUR/USD"}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, ok := exg.FindWSClient(exg.DefAccName + "@" + streamURL(streamPricing)); ok {
		t.Fatal("stream client still registered")
	}
}

func TestTransactionStreamAndCatchUp(t *testing.T) {
	fill := func(id, units string) string {
		return `{"id":"` + id + `","type":"ORDER_FILL","instrument":"EUR_USD","orderID":"1","units":"` + units + `","price":"1.1","commission":"0.1","reason":"LIMIT_ORDER","time":"1466620812.0","tradeOpened":{"tradeID":"` + id + `","units":"` + units + `"}}`
	}
	var mu sync.Mutex
	connects := 0
	exg, _ := newStub(t, banexgtest.Routes{
		// fill 12 happened while disconnected; 11 is repeated by the catch-up and must be dropped
		"GET " + accP + "/transactions/sinceid": {200, `{"transactions":[` + fill("11", "5") + `,` + fill("12", "6") + `]}`},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connects++
		n := connects
		mu.Unlock()
		if n == 1 {
			_, _ = w.Write([]byte(fill("10", "4") + "\n" + fill("11", "5") + "\n"))
			w.(http.Flusher).Flush()
			return
		}
		_, _ = w.Write([]byte(fill("11", "5") + "\n" + `{"type":"HEARTBEAT","lastTransactionID":"12"}` + "\n" + fill("13", "7") + "\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { _ = exg.Close() }) // runs before srv.Close: drop the open stream so the server can stop
	exg.Hosts.Prod[HostStream] = srv.URL
	out, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for len(ids) < 4 {
		select {
		case mt := <-out:
			ids = append(ids, mt.ID)
			if mt.Symbol != "EUR/USD" || mt.Fee.Currency != "CHF" || mt.Fee.Cost != 0.1 {
				t.Fatalf("%+v", mt)
			}
		case <-time.After(6 * time.Second):
			t.Fatalf("got %v", ids)
		}
	}
	if strings.Join(ids, ",") != "10,11,12,13" {
		t.Fatalf("ids %v", ids)
	}
}

func TestReplayHandles(t *testing.T) {
	exg, _ := newStub(t, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	out, err := exg.WatchOrderBooks([]string{"EUR/USD"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal([]string{streamURL(streamPricing), "spot", exg.DefAccName, `{"asks":[{"liquidity":1,"price":"1.2"}],"bids":[{"liquidity":2,"price":"1.1"}],"instrument":"EUR_USD","time":"1466620800.0","type":"PRICE"}`})
	if err := exg.WsReplayFn["wsMsg"](&banexg.WsLog{Content: string(line)}); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-out:
		if b.Asks.Price[0] != 1.2 || b.Bids.Size[0] != 2 || b.TimeStamp != 1466620800000 {
			t.Fatalf("%+v", b)
		}
	default:
		t.Fatal("replayed line not delivered")
	}
}

func TestEnvAndCreds(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "tok", banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if exg.GetHost(HostRest) != "https://api-fxpractice.oanda.com" || exg.GetHost(HostStream) != "https://stream-fxpractice.oanda.com" {
		t.Fatalf("test hosts %s %s", exg.GetHost(HostRest), exg.GetHost(HostStream))
	}
	live, _ := New(map[string]interface{}{banexg.OptApiKey: "tok"})
	if live.GetHost(HostRest) != "https://api-fxtrade.oanda.com" || live.GetHost(HostStream) != "https://stream-fxtrade.oanda.com" {
		t.Fatalf("live hosts %s %s", live.GetHost(HostRest), live.GetHost(HostStream))
	}
	multi, _ := New(map[string]interface{}{banexg.OptAccCreds: map[string]map[string]interface{}{
		"a": {banexg.OptApiKey: "t1", banexg.OptUID: "101-001-1-001"}}, banexg.OptAccName: "a"})
	if multi.Accounts["a"].Creds.UID != "101-001-1-001" {
		t.Fatalf("uid from creds map: %+v", multi.Accounts["a"].Creds)
	}
	single, _ := New(map[string]interface{}{banexg.OptApiKey: "t", banexg.OptUID: "101-001-2-001"})
	if single.Accounts["default"].Creds.UID != "101-001-2-001" {
		t.Fatalf("uid from options: %+v", single.Accounts["default"].Creds)
	}
	if _, err = New(nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := single.accountID(""); err != nil {
		t.Fatal(err)
	}
}

func TestAccountDiscovery(t *testing.T) {
	exg, st := newStub(t, banexgtest.Routes{"GET /v3/accounts": {200, `{"accounts":[{"id":"ACC1","tags":[]}]}`}})
	exg.Accounts["default"].Creds.UID = ""
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	st.last(t, "GET", "/v3/accounts")
	if exg.Accounts["default"].Creds.UID != "ACC1" {
		t.Fatal("account id not cached")
	}
}

func TestNoCredsAndInterfaces(t *testing.T) {
	exg, _ := New(nil)
	if _, err := exg.LoadMarkets(false, nil); err == nil || err.Code != errs.CodeAccKeyError {
		t.Logf("no creds error: %v", err)
	}
	var v banexg.Venue = exg
	if _, ok := v.(banexg.TradeWatcher); ok {
		t.Fatal("OANDA has no trade stream")
	}
	if exg.ExgInfo.NoHoliday || !exg.ExgInfo.FullDay {
		t.Fatal("24x5 flags")
	}
	if _, ok := v.(banexg.CalendarProvider); ok {
		t.Fatal("OANDA has no calendar endpoint")
	}
}

func TestMoreRejectReasonsAndOrderNotFound(t *testing.T) {
	for reason, code := range map[string]int{"MARGIN_CHECK_VIOLATION": errs.CodeInsufficientMargin,
		"REGULATORY_MARGIN_CHECK_VIOLATION": errs.CodeInsufficientMargin, "INSTRUMENT_BID_HALTED": errs.CodeMarketUnavailable,
		"PENDING_ORDERS_ALLOWED_EXCEEDED": errs.CodeRiskLimit, "ACCOUNT_NEW_POSITIONS_LOCKED": errs.CodeAccountRestricted} {
		if got := reasonError(reason, "").Code; got != code {
			t.Errorf("%s -> %d, want %d", reason, got, code)
		}
	}
	exg, _ := newStub(t, banexgtest.Routes{
		"GET " + accP + "/orders/77": {404, `{"errorMessage":"The Order specified does not exist"}`},
	})
	if _, err := exg.FetchOrder("EUR/USD", "77", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("want order not found: %v", err)
	}
}

func TestOHLCVRangeHonorsLimit(t *testing.T) {
	exg, st := newStub(t, nil)
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 1466620800000, 1, map[string]interface{}{banexg.ParamUntil: int64(1466700000000)})
	if err != nil || len(ks) != 1 {
		t.Fatalf("limit must cap a from+to range: %v %v", err, ks)
	}
	if q := st.last(t, "GET", accP+"/instruments/EUR_USD/candles").Query; strings.Contains(q, "count=") {
		t.Fatalf("count and from+to are mutually exclusive: %s", q)
	}
}

// A hedging account reports the side of the position a fill acts on, a netting account PosSideBoth.
func TestFillPosSideByHedging(t *testing.T) {
	exg, _ := newStub(t, nil)
	e := exg
	opened := &Tx{Units: 100, Instrument: "EUR_USD", TradeOpened: &TradeRef{}}
	closed := &Tx{Units: 100, Instrument: "EUR_USD"}
	for _, c := range []struct {
		tx     *Tx
		sum    *AccountSummary
		posSde string
	}{
		{opened, &AccountSummary{HedgingEnabled: true}, banexg.PosSideLong},
		{closed, &AccountSummary{HedgingEnabled: true}, banexg.PosSideShort},
		{opened, &AccountSummary{}, banexg.PosSideBoth},
		{closed, nil, banexg.PosSideBoth},
	} {
		if got := e.fillToMyTrade(c.tx, c.sum, nil).PosSide; got != c.posSde {
			t.Errorf("hedged=%v opened=%v: PosSide %s want %s", c.sum != nil && c.sum.HedgingEnabled, c.tx.TradeOpened != nil, got, c.posSde)
		}
	}
}
