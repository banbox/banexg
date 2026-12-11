package saxo

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/gob"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/gorilla/websocket"
)

const subDelay = 150 * time.Millisecond

type recorded = banexgtest.Req

type stub struct {
	mu   sync.Mutex
	reqs []recorded
	srv  *httptest.Server
}

func (s *stub) last(t *testing.T, method, path string) recorded {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.reqs) - 1; i >= 0; i-- {
		if s.reqs[i].Method == method && s.reqs[i].Path == path {
			return s.reqs[i]
		}
	}
	t.Fatalf("no %s %s request, got %+v", method, path, s.reqs)
	return recorded{}
}

// waitFor blocks until n requests of the route were seen (or 5 seconds passed).
func (s *stub) waitFor(method, path string, n int) {
	for end := time.Now().Add(5 * time.Second); s.count(method, path) < n && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *stub) count(method, path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.reqs {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

// newStub serves the fixtures under /openapi and the streaming socket under /stream/connect. extra maps
// "METHOD path" to {status, body} and overrides the fixtures. ws handles accepted sockets.
func newStub(t *testing.T, extra map[string][2]interface{}, ws func(c *websocket.Conn, r *http.Request, st *stub), opts map[string]interface{}) (*Saxo, *stub) {
	t.Helper()
	st := &stub{}
	routes := map[string]string{
		"GET /openapi/ref/v1/exchanges":                             banexgtest.Fixture(t, "exchanges.json"),
		"GET /openapi/port/v1/clients/me":                           banexgtest.Fixture(t, "client_me.json"),
		"GET /openapi/port/v1/balances":                             banexgtest.Fixture(t, "balance.json"),
		"GET /openapi/port/v1/netpositions/me":                      banexgtest.Fixture(t, "netpositions.json"),
		"GET /openapi/port/v1/orders/me":                            banexgtest.Fixture(t, "orders_me.json"),
		"GET /openapi/cs/v1/audit/orderactivities":                  banexgtest.Fixture(t, "activities.json"),
		"POST /openapi/trade/v2/orders":                             banexgtest.Fixture(t, "order_ok.json"),
		"PATCH /openapi/trade/v2/orders":                            banexgtest.Fixture(t, "order_ok.json"),
		"DELETE /openapi/trade/v2/orders/74993782":                  banexgtest.Fixture(t, "order_cancel.json"),
		"GET /openapi/ref/v1/instruments/tradingschedule/211/Stock": banexgtest.Fixture(t, "schedule.json"),
		"POST /openapi/trade/v1/prices/subscriptions":               banexgtest.Fixture(t, "price_snapshot.json"),
		"POST /openapi/ens/v1/activities/subscriptions":             `{"Snapshot":{}}`,
		"POST /openapi/port/v1/balances/subscriptions":              `{"Snapshot":` + banexgtest.Fixture(t, "balance.json") + `}`,
		"DELETE /openapi/trade/v1/prices/subscriptions/":            ``,
	}
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream/connect" {
			c, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			st.mu.Lock()
			st.reqs = append(st.reqs, recorded{Method: "WS", Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()})
			st.mu.Unlock()
			if ws != nil {
				ws(c, r, st)
			}
			return
		}
		body, _ := io.ReadAll(r.Body)
		st.mu.Lock()
		st.reqs = append(st.reqs, recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body), Header: r.Header.Clone()})
		st.mu.Unlock()
		key := r.Method + " " + r.URL.Path
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/subscriptions") {
			time.Sleep(subDelay) // lets stream messages overtake the snapshot
		}
		status, out := 200, routes[key]
		if v, ok := extra[key]; ok {
			status, out = v[0].(int), v[1].(string)
		} else if strings.HasPrefix(r.URL.Path, "/openapi/trade/v1/prices/subscriptions/") && r.Method == "DELETE" {
			status = 204
		} else if strings.HasPrefix(r.URL.Path, "/openapi/ref/v1/instruments/details") {
			if r.URL.Query().Get("AssetTypes") == "FxSpot" {
				out = banexgtest.Fixture(t, "details_fx.json")
			} else {
				out = banexgtest.Fixture(t, "details_stock.json")
			}
		} else if strings.HasPrefix(r.URL.Path, "/openapi/trade/v1/infoprices/list") {
			if r.URL.Query().Get("AssetType") == "FxSpot" {
				out = banexgtest.Fixture(t, "infoprices_fx.json")
			} else {
				out = banexgtest.Fixture(t, "infoprices_stock.json")
			}
		} else if r.URL.Path == "/openapi/chart/v3/charts" {
			if r.URL.Query().Get("AssetType") == "FxSpot" {
				out = banexgtest.Fixture(t, "chart_fx.json")
			} else {
				out = banexgtest.Fixture(t, "chart_stock.json")
			}
		} else if out == "" && r.Method != "DELETE" {
			status, out = 404, `{"Message":"no stub"}`
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(out))
	}))
	st.srv = srv
	t.Cleanup(srv.Close)
	o := map[string]interface{}{banexg.OptToken: "tok",
		banexg.OptHosts: map[string]string{HostRest: srv.URL + "/openapi", HostStream: srv.URL + "/stream", HostAuth: srv.URL + "/auth"}}
	for k, v := range opts {
		o[k] = v
	}
	exg, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	exg.RateLimit = 1 // the real limit is 120 requests per minute
	t.Cleanup(func() { _ = exg.Close() })
	return exg, st
}

func TestMarketsMapping(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	mar, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.last(t, "GET", "/openapi/ref/v1/exchanges").Header.Get("Authorization"); got != "Bearer tok" {
		t.Fatalf("auth header %q", got)
	}
	cases := []struct{ symbol, id, asset, real, base, quote string }{
		{"EUR/USD", "21:FxSpot", banexg.AssetForex, "", "EUR", "USD"},
		{"XAU/USD", "8176:FxSpot", banexg.AssetCFD, "", "XAU", "USD"},
		{"AAPL.US", "211:Stock", banexg.AssetStock, "XNAS", "AAPL", "USD"},
		{"0700.HK", "2227:Stock", banexg.AssetStock, "XHKG", "0700", "HKD"},
		{"TTE.FR", "4521:Stock", banexg.AssetStock, "XPAR", "TTE", "EUR"},
	}
	for _, c := range cases {
		m := mar[c.symbol]
		if m == nil {
			t.Fatalf("missing %s in %v", c.symbol, exg.GetCurMarkets())
		}
		if m.ID != c.id || m.Asset != c.asset || m.ExgReal != c.real || m.Base != c.base || m.Quote != c.quote ||
			m.Type != banexg.MarketSpot || m.Settle != c.quote {
			t.Fatalf("%s: %+v", c.symbol, m)
		}
		if got := exg.MarketByID(c.id, banexg.MarketSpot); got != m {
			t.Fatalf("by id %s", c.id)
		}
	}
	eur := mar["EUR/USD"]
	if eur.Precision.ModePrice != banexg.PrecModeTickSize || eur.Precision.Price != 0.00001 || eur.Limits.Amount.Min != 1000 ||
		eur.Limits.Amount.Max != 50000000 {
		t.Fatalf("eur %+v %+v", *eur.Precision, eur.Limits.Amount)
	}
	hk := mar["0700.HK"]
	if hk.Precision.Price != 0.001 || hk.Precision.ModeAmount != banexg.PrecModeTickSize || hk.Precision.Amount != 100 {
		t.Fatalf("hk precision %+v", *hk.Precision)
	}
	if hk.TimeZone != "Asia/Hong_Kong" {
		t.Fatalf("hk zone %q", hk.TimeZone)
	}
}

func TestStockSymbolRules(t *testing.T) {
	det := func(sym string) *Details { return &Details{Symbol: sym} }
	cases := []struct {
		sym, mic, country, code, suffix string
	}{
		{"AAPL:xnas", "XNAS", "US", "AAPL", "US"},
		{"BRK.B:xnys", "XNYS", "US", "BRK.B", "US"},
		{"700:xhkg", "XHKG", "HK", "0700", "HK"},
		{"9988:xhkg", "XHKG", "HK", "9988", "HK"},
		{"VOD:xlon", "XLON", "GB", "VOD", "GB"},
		{"600519:xshg", "XSHG", "CN", "600519", "SH"},
		{"ABC:xzzz", "XZZZ", "SE", "ABC", "SE"}, // unknown MIC: country code
		{"ABC:xyyy", "XYYY", "", "ABC", "XYYY"}, // unknown MIC, no country: the MIC
	}
	for _, c := range cases {
		code, suffix, mic, _ := stockSymbol(det(c.sym), &ExchangeInfo{IsoMic: c.mic, CountryCode: c.country})
		if code != c.code || suffix != c.suffix || mic != c.mic {
			t.Fatalf("%s -> %s.%s (%s), want %s.%s", c.sym, code, suffix, mic, c.code, c.suffix)
		}
	}
	// no exchange details: the MIC comes from the Saxo symbol
	if code, suffix, mic, _ := stockSymbol(det("AAPL:xnas"), nil); code != "AAPL" || suffix != "US" || mic != "XNAS" {
		t.Fatalf("no exchange: %s %s %s", code, suffix, mic)
	}
}

func TestExchangesOptionFilters(t *testing.T) {
	exg, _ := newStub(t, nil, nil, map[string]interface{}{banexg.OptExchanges: "XHKG"})
	mar, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mar["AAPL.US"] != nil || mar["0700.HK"] == nil || mar["EUR/USD"] == nil {
		t.Fatalf("filter: %v", exg.GetCurMarkets())
	}
}

func TestTickerAndBook(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Symbol != "EUR/USD" || tk.Bid != 1.0519 || tk.Ask != 1.0521 || tk.Last != 1.052 || tk.TimeStamp != 1740996000500 {
		t.Fatalf("fx ticker %+v", tk)
	}
	q := st.last(t, "GET", "/openapi/trade/v1/infoprices/list").Query
	if !strings.Contains(q, "AssetType=FxSpot") || !strings.Contains(q, "Uics=21") {
		t.Fatalf("query %s", q)
	}
	ts, err := exg.FetchTickers([]string{"AAPL.US"}, nil)
	if err != nil || len(ts) != 1 {
		t.Fatal(err, ts)
	}
	s := ts[0]
	if s.Last != 240.02 || s.High != 242 || s.PreviousClose != 238.5 || s.BaseVolume != 1234567 || math.Abs(s.Change-1.52) > 1e-9 || math.Abs(s.Percentage-1.52/238.5*100) > 1e-9 { // recomputed from Last and LastClose
		t.Fatalf("stock ticker %+v", s)
	}
	prices, err := banexgtest.PriceMap(exg, "AAPL.US", nil)
	if err != nil || prices["AAPL.US"] != 240.02 {
		t.Fatal(err, prices)
	}
	book, err := exg.FetchOrderBook("EUR/USD", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(book.Asks.Price) != 1 || book.Asks.Price[0] != 1.0521 || book.Bids.Price[0] != 1.0519 || book.Bids.Size[0] != 1500000 {
		t.Fatalf("book %+v %+v", book.Asks, book.Bids)
	}
	full, _ := exg.FetchOrderBook("EUR/USD", 0, nil)
	if len(full.Asks.Price) != 2 || full.Bids.Price[1] != 1.0518 || full.Asks.Size[1] != 2000000 {
		t.Fatalf("full book %+v %+v", full.Asks, full.Bids)
	}
	top, _ := exg.FetchOrderBook("AAPL.US", 0, nil) // no depth: best bid / ask
	if len(top.Asks.Price) != 1 || top.Asks.Price[0] != 240.05 || top.Bids.Size[0] != 200 {
		t.Fatalf("top of book %+v %+v", top.Asks, top.Bids)
	}
}

func TestOHLCV(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 0, 2, nil)
	if err != nil || len(ks) != 2 {
		t.Fatal(err, ks)
	}
	if ks[0].Time != 1740988800000 || ks[1].Time-ks[0].Time != 3600000 {
		t.Fatalf("times %+v", ks)
	}
	if ks[0].Open != 1.051 || ks[0].High != 1.053 || ks[0].Close != 1.052 {
		t.Fatalf("mid candle %+v", ks[0])
	}
	q := st.last(t, "GET", "/openapi/chart/v3/charts").Query
	if !strings.Contains(q, "Horizon=60") || !strings.Contains(q, "Mode=UpTo") || !strings.Contains(q, "Count=2") {
		t.Fatalf("query %s", q)
	}
	bid, _ := exg.FetchOHLCV("EUR/USD", "1h", 0, 2, map[string]interface{}{banexg.ParamPriceType: "bid"})
	if bid[0].Open != 1.0509 {
		t.Fatalf("bid candle %+v", bid[0])
	}
	days, err := exg.FetchOHLCV("AAPL.US", "1d", 1740960000000, 2, nil)
	if err != nil || len(days) != 2 || days[1].Close != 242 || days[0].Volume != 1234567 {
		t.Fatal(err, days)
	}
	if q = st.last(t, "GET", "/openapi/chart/v3/charts").Query; !strings.Contains(q, "Mode=From") || !strings.Contains(q, "Horizon=1440") {
		t.Fatalf("query %s", q)
	}
	if _, err = exg.FetchOHLCV("EUR/USD", "7m", 0, 2, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("bad timeframe: %v", err)
	}
}

func TestBalanceAndPositions(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bal.Total["USD"] != 10000.5 || bal.Free["USD"] != 9000.25 || bal.Used["USD"] != 1000.25 || bal.Assets["USD"].UPol != 12.5 {
		t.Fatalf("balance %+v", bal)
	}
	if q := st.last(t, "GET", "/openapi/port/v1/balances").Query; !strings.Contains(q, "AccountKey=AK1%3D%3D") || !strings.Contains(q, "ClientKey=CK1%3D%3D") {
		t.Fatalf("query %s", q)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 2 { // the CFD position is not a loaded market
		t.Fatalf("positions %+v", pos)
	}
	if pos[0].Symbol != "EUR/USD" || pos[0].Side != "long" || pos[0].Contracts != 100000 || pos[0].EntryPrice != 1.05 {
		t.Fatalf("long %+v", pos[0])
	}
	if pos[1].Symbol != "AAPL.US" || pos[1].Side != "short" || pos[1].Contracts != 10 || pos[1].UnrealizedPnl != 50 {
		t.Fatalf("short %+v", pos[1])
	}
	only, _ := exg.FetchAccountPositions([]string{"AAPL.US"}, nil)
	if len(only) != 1 {
		t.Fatalf("filtered %+v", only)
	}
}

func TestOrderBody(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	m, _ := exg.GetMarket("AAPL.US")
	body, err := exg.orderBody(m, banexg.OdTypeLimit, banexg.OdSideBuy, 100, 230.123, map[string]interface{}{
		banexg.ParamClientOrderId: "my-ref-1", banexg.ParamTimeInForce: "GTD", banexg.ParamGoodTillDate: int64(1740996000000)})
	if err != nil {
		t.Fatal(err)
	}
	dur := body["OrderDuration"].(map[string]interface{})
	if body["AccountKey"] != "AK1==" || body["Uic"] != int64(211) || body["AssetType"] != "Stock" || body["BuySell"] != "Buy" ||
		body["OrderType"] != "Limit" || body["OrderPrice"] != 230.12 || body["ManualOrder"] != false || body["ExternalReference"] != "my-ref-1" ||
		dur["DurationType"] != "GoodTillDate" || dur["ExpirationDateTime"] != "2025-03-03T10:00:00" {
		t.Fatalf("body %+v", body)
	}
	// stock stop orders are triggered by trades, forex stops by quotes; market orders default to DayOrder
	stop, err := exg.orderBody(m, banexg.OdTypeStopMarket, banexg.OdSideSell, 5, 0, map[string]interface{}{banexg.ParamTriggerPrice: 200.0})
	if err != nil || stop["OrderType"] != "StopIfTraded" || stop["OrderPrice"] != 200.0 {
		t.Fatalf("stop %+v %v", stop, err)
	}
	fx, _ := exg.GetMarket("EUR/USD")
	fstop, err := exg.orderBody(fx, banexg.OdTypeStopMarket, banexg.OdSideSell, 1000, 1.04, nil)
	if err != nil || fstop["OrderType"] != "Stop" || fstop["BuySell"] != "Sell" {
		t.Fatalf("fx stop %+v %v", fstop, err)
	}
	mkt, _ := exg.orderBody(fx, banexg.OdTypeMarket, banexg.OdSideBuy, 1000, 0, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt})
	if mkt["OrderDuration"].(map[string]interface{})["DurationType"] != "DayOrder" || mkt["ExecuteAtTradingSession"] != "All" {
		t.Fatalf("market %+v", mkt)
	}
	sl, err := exg.orderBody(m, banexg.OdTypeStopLimit, banexg.OdSideSell, 5, 199.5, map[string]interface{}{banexg.ParamTriggerPrice: 200.0})
	if err != nil || sl["OrderType"] != "StopLimit" || sl["OrderPrice"] != 200.0 || sl["StopLimitPrice"] != 199.5 {
		t.Fatalf("stop limit %+v %v", sl, err)
	}
	tr, err := exg.orderBody(m, banexg.OdTypeTrailingStopMarket, banexg.OdSideSell, 5, 0, map[string]interface{}{
		banexg.ParamTriggerPrice: 200.0, banexg.ParamTrailingDistance: 2.0, banexg.ParamTrailingStep: 0.5})
	if err != nil || tr["OrderType"] != "TrailingStopIfTraded" || tr["TrailingStopDistanceToMarket"] != 2.0 {
		t.Fatalf("trailing %+v %v", tr, err)
	}
	if night, err := exg.orderBody(m, banexg.OdTypeLimit, banexg.OdSideBuy, 5, 200, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionNight}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("night session %+v %v", night, err)
	}
	// a GTD order reports its expiry (inferred payload: the recorded orders have no GoodTillDate)
	gtd := exg.parseOrder(&OrderRaw{OrderId: "1", AssetType: atStock, Duration: Duration{DurationType: "GoodTillDate", ExpirationDateTime: "2026-12-31T21:00:00.000000Z"}}, nil)
	if gtd.ExpireTime != 1798750800000 || gtd.TimeInForce != banexg.TimeInForceGTD {
		t.Fatalf("gtd %d %q", gtd.ExpireTime, gtd.TimeInForce)
	}
	bad := []struct {
		odType string
		amount float64
		price  float64
		args   map[string]interface{}
		code   int
	}{
		{banexg.OdTypeLimit, 100, 0, nil, errs.CodeParamRequired},
		{banexg.OdTypeStopLimit, 100, 10, nil, errs.CodeParamRequired},
		{banexg.OdTypeLimit, 100, 10, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}, errs.CodeParamRequired},
		{banexg.OdTypeLimit, 100, 10, map[string]interface{}{banexg.ParamTimeInForce: "GTX"}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, 100, 10, map[string]interface{}{banexg.ParamPostOnly: true}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, 100, 10, map[string]interface{}{banexg.ParamClientOrderId: strings.Repeat("x", 51)}, errs.CodeParamInvalid},
		{banexg.OdTypeTakeProfitMarket, 100, 10, nil, errs.CodeNotSupport},
	}
	for i, c := range bad {
		if _, err = exg.orderBody(m, c.odType, banexg.OdSideBuy, c.amount, c.price, c.args); err == nil || err.Code != c.code {
			t.Fatalf("case %d: %v, want code %d", i, err, c.code)
		}
	}
}

func TestTickSchemeRounding(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	hk, _ := exg.GetMarket("0700.HK")
	for in, want := range map[float64]float64{0.2: 0.2, 5.123: 5.12, 15.029: 15.02, 80.07: 80.05, 450.26: 450.3, 900.13: 900.2} {
		got, err := exg.PrecPrice(hk, in)
		if err != nil || got < want-1e-9 || got > want+1e-9 {
			t.Fatalf("round %v = %v (%v), want %v", in, got, err, want)
		}
	}
	// a band's HighPrice itself stays in its band (0.5 is a 0.005 price, 500 a 0.1 price)
	for in, want := range map[float64]float64{0.5: 0.5, 500: 500, 500.04: 500, 500.15: 500.2, 100.04: 100} {
		if got, err := exg.PrecPrice(hk, in); err != nil || math.Abs(got-want) > 1e-9 {
			t.Fatalf("round %v = %v (%v), want %v", in, got, err, want)
		}
	}
	// Saxo says odd lots cannot be traded at all, so the lot is the amount step: 250 shares become 200
	if hk.Rules == nil || hk.Rules.OddLot != banexg.OddLotNone || hk.Precision.Amount != hk.Stock.LotSize || hk.Rules.BuyQtyStep != hk.Stock.LotSize {
		t.Fatalf("odd lot rule %+v %+v", hk.Rules, hk.Precision)
	}
	body, err := exg.orderBody(hk, banexg.OdTypeLimit, banexg.OdSideBuy, 250, 400, nil)
	if err != nil || body["Amount"] != 200.0 {
		t.Fatalf("lot rounding %+v %v", body, err)
	}
}

func TestCreateCancelOrders(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	od, err := exg.CreateOrder("AAPL.US", banexg.OdTypeLimit, banexg.OdSideBuy, 100, 230.5, map[string]interface{}{
		banexg.ParamClientOrderId: "my-ref-1", ParamRequestID: "req-1"})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "74993782" || od.Symbol != "AAPL.US" || od.Status != banexg.OdStatusOpen || od.ClientOrderID != "my-ref-1" || od.TimeInForce != "DAY" { // stocks default to DAY
		t.Fatalf("order %+v", od)
	}
	req := st.last(t, "POST", "/openapi/trade/v2/orders")
	if req.Header.Get("x-request-id") != "req-1" {
		t.Fatalf("headers %v", req.Header)
	}
	var body map[string]interface{}
	if err2 := json.Unmarshal([]byte(req.Body), &body); err2 != nil || body["Amount"] != 100.0 || body["OrderType"] != "Limit" ||
		body["ExternalReference"] != "my-ref-1" || body["ManualOrder"] != false {
		t.Fatalf("body %s %v", req.Body, err2)
	}
	if _, has := body[ParamRequestID]; has {
		t.Fatal("request id leaked into the body")
	}
	can, err := exg.CancelOrder("74993782", "AAPL.US", nil)
	if err != nil || can.Status != banexg.OdStatusCanceled || can.ID != "74993782" {
		t.Fatal(err, can)
	}
	if q := st.last(t, "DELETE", "/openapi/trade/v2/orders/74993782").Query; q != "AccountKey=AK1%3D%3D" {
		t.Fatalf("cancel query %s", q)
	}
}

func TestOrderErrors(t *testing.T) {
	exg, st := newStub(t, map[string][2]interface{}{"POST /openapi/trade/v2/orders": {202, banexgtest.Fixture(t, "order_trade_not_completed.json")}}, nil, nil)
	_, err := exg.CreateOrder("AAPL.US", banexg.OdTypeLimit, banexg.OdSideBuy, 100, 230.5, nil)
	if err == nil || err.Code != errs.CodeExecutionUnknown || !strings.Contains(err.Message(), "74993800") {
		t.Fatalf("202 TradeNotCompleted: %v", err)
	}
	if st.count("POST", "/openapi/trade/v2/orders") != 1 {
		t.Fatal("trading requests must not be retried")
	}
	cases := []struct {
		status int
		body   string
		code   int
	}{
		{400, banexgtest.Fixture(t, "order_rejected.json"), errs.CodePrecisionViolation},
		{400, `{"ErrorInfo":{"ErrorCode":"InsufficientCash","Message":"x"},"Orders":[{"ErrorInfo":{"ErrorCode":"OrderNotPlaced"}}]}`, errs.CodeInsufficientFunds},
		{400, `{"Orders":[{"ErrorInfo":{"ErrorCode":"WouldExceedMargin","Message":"x"}}]}`, errs.CodeInsufficientMargin},
		{400, `{"ErrorCode":"InvalidModelState","Message":"bad","ModelState":{"Amount":["too small"]}}`, errs.CodeParamInvalid},
		{400, `{"ErrorInfo":{"ErrorCode":"IllegalInstrumentId","Message":"x"}}`, errs.CodeSymbolInvalid},
		{400, `{"ErrorInfo":{"ErrorCode":"MarketClosed","Message":"x"}}`, errs.CodeMarketUnavailable},
		{400, `{"ErrorInfo":{"ErrorCode":"SomethingNew","Message":"x"}}`, errs.CodeOrderRejected},
		{409, ``, errs.CodeDuplicateRequest},
		{502, ``, errs.CodeExecutionUnknown},
	}
	for i, c := range cases {
		e2, _ := newStub(t, map[string][2]interface{}{"POST /openapi/trade/v2/orders": {c.status, c.body}}, nil, nil)
		_, err = e2.CreateOrder("AAPL.US", banexg.OdTypeLimit, banexg.OdSideBuy, 100, 230.5, nil)
		if err == nil || err.Code != c.code {
			t.Fatalf("case %d (%d): %v, want code %d", i, c.status, err, c.code)
		}
	}
	// a 200 answer carrying an error is still an error
	e3, _ := newStub(t, map[string][2]interface{}{"POST /openapi/trade/v2/orders": {200, `{"ErrorInfo":{"ErrorCode":"OrderNotFound","Message":"x"}}`}}, nil, nil)
	if _, err = e3.CreateOrder("AAPL.US", banexg.OdTypeLimit, banexg.OdSideBuy, 100, 230.5, nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("200 with ErrorInfo: %v", err)
	}
	// read endpoints: plain errors
	e4, _ := newStub(t, map[string][2]interface{}{"GET /openapi/port/v1/balances": {400, `{"ErrorCode":"InvalidRequest","Message":"m"}`}}, nil, nil)
	if _, err = e4.FetchBalance(nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("balance error: %v", err)
	}
}

func TestOpenOrdersAndFetchOrder(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	ods, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(ods) != 2 {
		t.Fatal(err, ods)
	}
	if q := st.last(t, "GET", "/openapi/port/v1/orders/me").Query; !strings.Contains(q, "Status=All") {
		t.Fatalf("query %s", q)
	}
	a, b := ods[0], ods[1]
	if a.ID != "74993782" || a.Symbol != "AAPL.US" || a.Side != "buy" || a.Type != banexg.OdTypeLimit || a.Price != 230.5 ||
		a.Amount != 100 || a.Remaining != 100 || a.Status != banexg.OdStatusOpen || a.TimeInForce != "GTC" || a.ClientOrderID != "my-ref-1" ||
		a.Timestamp != 1741010400000 {
		t.Fatalf("limit order %+v", a)
	}
	if b.Symbol != "EUR/USD" || b.Side != "sell" || b.Type != banexg.OdTypeStopLimit || b.TriggerPrice != 1.04 || b.Price != 1.039 ||
		b.Status != banexg.OdStatusPartFilled || b.Filled != 4000 || b.Remaining != 6000 {
		t.Fatalf("stop limit order %+v", b)
	}
	only, _ := exg.FetchOpenOrders("EUR/USD", 0, 0, nil)
	if len(only) != 1 || only[0].ID != "74993790" {
		t.Fatalf("symbol filter %+v", only)
	}
	got, err := exg.FetchOrder("AAPL.US", "74993782", nil)
	if err != nil || got.Status != banexg.OdStatusOpen {
		t.Fatal(err, got)
	}
	// finished orders come from the audit trail
	done, err := exg.FetchOrder("AAPL.US", "74993700", nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != banexg.OdStatusFilled || done.Filled != 100 || done.Remaining != 0 {
		t.Fatalf("finished order %+v", done)
	}
	if q := st.last(t, "GET", "/openapi/cs/v1/audit/orderactivities").Query; !strings.Contains(q, "OrderId=74993700") || !strings.Contains(q, "EntryType=Last") {
		t.Fatalf("activities query %s", q)
	}
	if _, err = exg.FetchOrder("AAPL.US", "1", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("unknown order: %v", err)
	}
	hist, err := exg.FetchOrders("AAPL.US", 1740960000000, 10, nil)
	if err != nil || len(hist) != 1 || hist[0].ID != "74993700" {
		t.Fatal(err, hist)
	}
}

func TestEditOrder(t *testing.T) {
	exg, st := newStub(t, nil, nil, nil)
	od, err := exg.EditOrder("AAPL.US", "74993782", "buy", 150, 231.456, nil)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err2 := json.Unmarshal([]byte(st.last(t, "PATCH", "/openapi/trade/v2/orders").Body), &body); err2 != nil {
		t.Fatal(err2)
	}
	if body["OrderId"] != "74993782" || body["Amount"] != 150.0 || body["OrderPrice"] != 231.46 || body["OrderType"] != "Limit" ||
		body["AccountKey"] != "AK1==" || body["AssetType"] != "Stock" || body["ExternalReference"] != "my-ref-1" ||
		body["OrderDuration"].(map[string]interface{})["DurationType"] != "GoodTillCancel" {
		t.Fatalf("patch body %+v", body)
	}
	if od.ID != "74993782" || od.Amount != 150 || od.Price != 231.456 {
		t.Fatalf("edited %+v", od)
	}
	if _, err = exg.EditOrder("AAPL.US", "1", "buy", 1, 0, nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("edit of unknown order: %v", err)
	}
}

func TestCalendar(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	start := time.Date(2025, 3, 3, 0, 0, 0, 0, time.UTC).UnixMilli()
	days, err := exg.FetchCalendar("AAPL.US", start, start+48*3600*1000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 1 || days[0].Date != "2025-03-03" || len(days[0].Sessions) != 3 {
		t.Fatalf("days %+v", days)
	}
	kinds := []string{days[0].Sessions[0].Kind, days[0].Sessions[1].Kind, days[0].Sessions[2].Kind}
	if kinds[0] != banexg.SessionPre || kinds[1] != banexg.SessionRegular || kinds[2] != banexg.SessionPost {
		t.Fatalf("kinds %v", kinds)
	}
	if byMic, err2 := exg.FetchCalendar("XNAS", start, 0, nil); err2 != nil || len(byMic) != 1 {
		t.Fatalf("calendar by MIC: %v %+v", err2, byMic)
	}
	if _, err = exg.FetchCalendar("NOPE.US", 0, 0, nil); err == nil {
		t.Fatal("unknown symbol")
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
	span, err := exg.FetchCalendarSpan("AAPL.US", nil)
	if err != nil || span.From != "2025-03-03" || span.To != "2025-03-04" { // the closed period runs to 04:00 of the 4th
		t.Fatalf("span %+v %v", span, err)
	}
}

// The recorded schedule of a US stock: the overnight session belongs to the date it ends on, days are New York dates.
func TestCalendarOvernight(t *testing.T) {
	exg, _ := newStub(t, map[string][2]interface{}{
		"GET /openapi/ref/v1/instruments/tradingschedule/211/Stock": {200, banexgtest.Fixture(t, "live_schedule.json")},
	}, nil, nil)
	days, err := exg.FetchCalendar("AAPL.US", 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0].Date != "2026-12-08" || days[1].Date != "2026-12-09" || len(days[0].Sessions) != 3 || len(days[1].Sessions) != 4 {
		t.Fatalf("days %+v", days)
	}
	night := days[1].Sessions[0]
	if night.Kind != banexg.SessionNight || night.Start != time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC).UnixMilli() ||
		night.End != time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("overnight %+v", night)
	}
	// only the requested dates, both ends included
	at := time.Date(2026, 12, 9, 18, 0, 0, 0, time.UTC).UnixMilli()
	if one, _ := exg.FetchCalendar("AAPL.US", at, at, nil); len(one) != 1 || one[0].Date != "2026-12-09" {
		t.Fatalf("one day %+v", one)
	}
	// dates the schedule does not hold are not answered
	if none, _ := exg.FetchCalendar("AAPL.US", at+30*86400000, at+40*86400000, nil); len(none) != 0 {
		t.Fatalf("unknown dates %+v", none)
	}
}

// Forex has no exchange zone: UTC dates, and the session that trades through the night is cut at 00:00 UTC.
func TestCalendarForex(t *testing.T) {
	exg, _ := newStub(t, map[string][2]interface{}{
		"GET /openapi/ref/v1/instruments/tradingschedule/21/FxSpot": {200, `{"Sessions":[
			{"StartTime":"2025-03-02T18:00:00Z","EndTime":"2025-03-04T22:00:00Z","State":"AutomatedTrading"},
			{"StartTime":"2025-03-04T22:00:00Z","EndTime":"2025-03-04T22:05:00Z","State":"Closed"},
			{"StartTime":"2025-03-04T22:05:00Z","EndTime":"2025-03-05T22:00:00Z","State":"AutomatedTrading"}]}`},
	}, nil, nil)
	days, err := exg.FetchCalendar("EUR/USD", 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := banexg.CheckCalendar(days, time.UTC); err != nil {
		t.Fatal(err)
	}
	var dates []string
	total := int64(0)
	for _, d := range days {
		dates = append(dates, d.Date)
		for _, s := range d.Sessions {
			total += s.End - s.Start
		}
	}
	if strings.Join(dates, ",") != "2025-03-02,2025-03-03,2025-03-04,2025-03-05" {
		t.Fatalf("dates %v", dates)
	}
	if want := int64((52*60 + 23*60 + 55) * 60000); total != want { // nothing is dropped
		t.Fatalf("traded time %d want %d", total, want)
	}
	if n := len(days[2].Sessions); n != 2 { // 00:00-22:00 and 22:05-24:00
		t.Fatalf("4th: %d sessions", n)
	}
}

func TestTokenRefresh(t *testing.T) {
	var mu sync.Mutex
	auth := ""
	var tokens []string
	exg, st := newStub(t, nil, nil, map[string]interface{}{
		banexg.OptToken: "old", banexg.OptApiSecret: "sec", banexg.OptRefreshToken: "ref0", banexg.OptApiKey: "app",
		banexg.OptOnToken: func(_ string, tk banexg.Token) {
			mu.Lock()
			tokens = append(tokens, tk.AccessToken+"|"+tk.RefreshToken)
			mu.Unlock()
		}})
	// the server rejects "old" once and serves the refresh endpoint
	st.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		st.reqs = append(st.reqs, recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body), Header: r.Header.Clone()})
		mu.Unlock()
		switch {
		case r.URL.Path == "/auth/token":
			auth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(banexgtest.Fixture(t, "token.json")))
		case r.Header.Get("Authorization") == "Bearer old":
			w.WriteHeader(401)
		case r.URL.Path == "/openapi/port/v1/clients/me":
			_, _ = w.Write([]byte(banexgtest.Fixture(t, "client_me.json")))
		case r.URL.Path == "/openapi/port/v1/balances":
			_, _ = w.Write([]byte(banexgtest.Fixture(t, "balance.json")))
		default:
			w.WriteHeader(404)
		}
	})
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	form := st.last(t, "POST", "/auth/token").Body
	if !strings.Contains(form, "grant_type=refresh_token") || !strings.Contains(form, "refresh_token=ref0") {
		t.Fatalf("refresh form %s", form)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("app:sec")); auth != want {
		t.Fatalf("basic auth %q", auth)
	}
	if got := st.last(t, "GET", "/openapi/port/v1/balances").Header.Get("Authorization"); got != "Bearer NEWTOK" {
		t.Fatalf("retried with %q", got)
	}
	acc, _ := exg.GetAccount("")
	if acc.Data[banexg.OptRefreshToken] != "NEWREF" { // the refresh token rotates
		t.Fatalf("refresh token %q", acc.Data[banexg.OptRefreshToken])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(tokens) != 1 || tokens[0] != "NEWTOK|NEWREF" {
		t.Fatalf("OnToken %v", tokens)
	}
}

func TestUnauthorizedWithoutRefresh(t *testing.T) {
	exg, _ := newStub(t, map[string][2]interface{}{"GET /openapi/port/v1/clients/me": {401, ``}}, nil, nil)
	if _, err := exg.FetchBalance(nil); err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("expected unauthorized: %v", err)
	}
}

func TestJwtExpiry(t *testing.T) {
	tok := "x." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1741000000}`)) + ".z"
	if utils.JWTExpiry(tok) != 1741000000000 || utils.JWTExpiry("opaque") != 0 {
		t.Fatal("jwt expiry")
	}
}

func TestEnvAndInterfaces(t *testing.T) {
	sim, err := New(map[string]interface{}{banexg.OptToken: "t", banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if sim.GetHost(HostRest) != "https://gateway.saxobank.com/sim/openapi" ||
		sim.wsURL() != "wss://sim-streaming.saxobank.com/sim/oapi/streaming/ws/connect" ||
		sim.GetHost(HostAuth) != "https://sim.logonvalidation.net" {
		t.Fatalf("sim hosts %s %s %s", sim.GetHost(HostRest), sim.wsURL(), sim.GetHost(HostAuth))
	}
	live, _ := New(map[string]interface{}{banexg.OptToken: "t"})
	if live.GetHost(HostRest) != "https://gateway.saxobank.com/openapi" ||
		live.wsURL() != "wss://live-streaming.saxobank.com/oapi/streaming/ws/connect" ||
		live.GetHost(HostAuth) != "https://live.logonvalidation.net" {
		t.Fatalf("live hosts %s %s %s", live.GetHost(HostRest), live.wsURL(), live.GetHost(HostAuth))
	}
	sx, err := New(map[string]interface{}{banexg.OptToken: "t"})
	if err != nil {
		t.Fatal(err)
	}
	var v banexg.Venue = sx
	if _, ok := v.(banexg.TradeWatcher); ok {
		t.Fatal("no trade stream")
	}
	if _, ok := v.(banexg.OHLCVWatcher); ok {
		t.Fatal("no ohlcv stream")
	}
}

func TestErrorMapping(t *testing.T) {
	risky := &banexg.Entry{Risky: true}
	if err := mapApiError(risky, 400, `{"ErrorInfo":{"ErrorCode":"OrderNotFound","Message":"gone"}}`); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("%v", err)
	}
	if err := mapBodyError(&banexg.Entry{}, 200, `{"ErrorInfo":{"ErrorCode":"X"}}`); err != nil {
		t.Fatal("read endpoints are not checked for body errors")
	}
	if err := mapBodyError(risky, 200, `{"OrderId":"1"}`); err != nil {
		t.Fatalf("clean answer: %v", err)
	}
	if err := mapApiError(nil, 400, `not json`); err != nil {
		t.Fatal("unknown bodies are left to the root")
	}
}

// ---- stream frames ----

// frame builds one message of a stream frame per the documented layout.
func frame(id uint64, ref string, format byte, payload string) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, id)
	b = append(b, 0, 0, byte(len(ref)))
	b = append(b, ref...)
	b = append(b, format)
	sz := make([]byte, 4)
	binary.LittleEndian.PutUint32(sz, uint32(len(payload)))
	b = append(b, sz...)
	return append(b, payload...)
}

func TestParseFramesDocumentedBytes(t *testing.T) {
	// the wire example of the saxo_openapi test suite: id 101, reference "H_47", JSON, 122 bytes
	payload := strings.Repeat("x", 122)
	raw := []byte("e\x00\x00\x00\x00\x00\x00\x00" + "\x00\x00" + "\x04" + "H_47" + "\x00" + "z\x00\x00\x00" + payload)
	msgs, err := parseFrames(raw)
	if err != nil || len(msgs) != 1 {
		t.Fatal(err, msgs)
	}
	m := msgs[0]
	if m.ID != 101 || m.Ref != "H_47" || m.Format != 0 || string(m.Payload) != payload {
		t.Fatalf("%+v", m)
	}
	// several messages in one frame, including a control message and a 64KiB+ payload
	big := strings.Repeat("a", 70000)
	multi := append(frame(7, "p211-Stock", 0, `{"a":1}`), frame(8, "_heartbeat", 0, `[]`)...)
	multi = append(multi, frame(0x1_0000_0001, "r", 1, big)...)
	msgs, err = parseFrames(multi)
	if err != nil || len(msgs) != 3 {
		t.Fatal(err, len(msgs))
	}
	if msgs[0].ID != 7 || msgs[0].Ref != "p211-Stock" || msgs[1].Ref != "_heartbeat" || msgs[2].ID != 0x1_0000_0001 ||
		msgs[2].Format != 1 || len(msgs[2].Payload) != 70000 {
		t.Fatalf("%+v", msgs)
	}
	// empty reference id, truncated frames
	if msgs, err = parseFrames(frame(1, "", 0, `{}`)); err != nil || len(msgs) != 1 || msgs[0].Ref != "" {
		t.Fatal(err, msgs)
	}
	for _, cut := range []int{5, 11, 14, 18} {
		if _, err = parseFrames(frame(1, "abc", 0, `{"k":1}`)[:cut]); err == nil {
			t.Fatalf("cut at %d should fail", cut)
		}
	}
	if _, err = parseFrames(frame(1, "abc", 0, `{"k":1}`)[:len(frame(1, "abc", 0, `{"k":1}`))-1]); err == nil {
		t.Fatal("short payload should fail")
	}
	if msgs, err = parseFrames(nil); err != nil || len(msgs) != 0 {
		t.Fatal("empty frame")
	}
}

func TestMergeDelta(t *testing.T) {
	state := map[string]interface{}{}
	apply := func(s string) {
		var d map[string]interface{}
		if err := json.Unmarshal([]byte(s), &d); err != nil {
			t.Fatal(err)
		}
		mergeDelta(state, d)
	}
	apply(`{"Quote":{"Ask":1.2,"Bid":1.1,"Mid":1.15},"MarketDepth":{"Ask":[1.2,1.3],"AskSize":[1,2]}}`)
	apply(`{"Quote":{"Bid":1.11},"MarketDepth":{"Ask":[1.25]}}`) // arrays replace, objects merge
	raw, _ := json.Marshal(state)
	var p Price
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Quote.Ask != 1.2 || p.Quote.Bid != 1.11 || p.Quote.Mid != 1.15 || len(p.MarketDepth.Ask) != 1 || p.MarketDepth.Ask[0] != 1.25 ||
		len(p.MarketDepth.AskSize) != 2 {
		t.Fatalf("%+v %+v", p.Quote, p.MarketDepth)
	}
}

// ---- stream end to end ----

func readyBook(t *testing.T, out chan *banexg.OrderBook) *banexg.OrderBook {
	t.Helper()
	select {
	case b := <-out:
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("no book")
		return nil
	}
}

func TestOrderBookStream(t *testing.T) {
	var mu sync.Mutex
	conns := 0
	var queries []string
	send := make(chan []byte, 8)
	exg, st := newStub(t, nil, func(c *websocket.Conn, r *http.Request, st *stub) {
		mu.Lock()
		conns++
		n := conns
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		// a delta that arrives before the snapshot of the subscription must be applied after it
		_ = c.WriteMessage(websocket.BinaryMessage, append(frame(1, "p211-Stock", 0, `[{"MarketDepth":{"Bid":[241],"BidSize":[10]}}]`), frame(2, "_heartbeat", 0, `[{"ReferenceId":"_heartbeat","Heartbeats":[{"OriginatingReferenceId":"p211-Stock","Reason":"NoNewData"}]}]`)...))
		if n == 1 {
			for b := range send {
				if b == nil {
					return // drop the connection: the stream must reconnect and subscribe again
				}
				_ = c.WriteMessage(websocket.BinaryMessage, b)
			}
		} else {
			time.Sleep(time.Second)
		}
	}, nil)
	out, err := exg.WatchOrderBooks([]string{"AAPL.US"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	sub := st.last(t, "POST", "/openapi/trade/v1/prices/subscriptions")
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(sub.Body), &body)
	args := body["Arguments"].(map[string]interface{})
	if body["ReferenceId"] != "p211-Stock" || body["Format"] != "application/json" || !strings.HasPrefix(body["ContextId"].(string), "banexg") ||
		args["Uic"] != 211.0 || args["AssetType"] != "Stock" {
		t.Fatalf("subscription %s", sub.Body)
	}
	if !strings.Contains(strings.Join(queries, ""), "contextId="+body["ContextId"].(string)) {
		mu.Lock()
		q := queries
		mu.Unlock()
		if !strings.Contains(strings.Join(q, ""), "contextId="+body["ContextId"].(string)) {
			t.Fatalf("socket query %v vs context %v", q, body["ContextId"])
		}
	}
	first := readyBook(t, out) // the snapshot with the delta that overtook it
	first.Bids.Lock.Lock()
	bid, nAsk := first.Bids.Price[0], len(first.Asks.Price)
	first.Bids.Lock.Unlock()
	if first.Symbol != "AAPL.US" || first.Asks.Price[0] != 240.05 || nAsk != 2 || bid != 241 {
		t.Fatalf("snapshot book %+v %+v", first.Asks, first.Bids)
	}
	send <- frame(3, "p211-Stock", 0, `[{"Quote":{"Ask":241.5},"MarketDepth":{"Ask":[241.5],"AskSize":[50]}}]`)
	third := readyBook(t, out)
	if third != first {
		t.Fatal("the book of a symbol must be one persistent object")
	}
	third.Asks.Lock.Lock()
	ask, size := third.Asks.Price[0], third.Asks.Size[0]
	third.Asks.Lock.Unlock()
	if ask != 241.5 || size != 50 {
		t.Fatalf("delta not applied: %v %v", ask, size)
	}
	// reconnect: a new context, subscribed again, and the snapshot is pushed again
	send <- nil
	readyBook(t, out)
	deadline := time.Now().Add(5 * time.Second)
	for st.count("POST", "/openapi/trade/v1/prices/subscriptions") < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if st.count("POST", "/openapi/trade/v1/prices/subscriptions") < 2 {
		t.Fatal("not subscribed again after the reconnect")
	}
	if err = exg.UnWatchOrderBooks([]string{"AAPL.US"}, nil); err != nil {
		t.Fatal(err)
	}
	if st.count("DELETE", "/openapi/trade/v1/prices/subscriptions/"+lastContext(t, st)+"/p211-Stock") == 0 {
		t.Fatal("subscription not deleted")
	}
	close(send)
}

func lastContext(t *testing.T, st *stub) string {
	t.Helper()
	req := st.last(t, "POST", "/openapi/trade/v1/prices/subscriptions")
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(req.Body), &body)
	return body["ContextId"].(string)
}

func TestMyTradesStream(t *testing.T) {
	fill := banexgtest.Fixture(t, "ens_fill.json")
	exg, st := newStub(t, nil, func(c *websocket.Conn, r *http.Request, st *stub) {
		time.Sleep(200 * time.Millisecond)                                                  // after the subscription is registered
		both := append(frame(1, "ens-orders", 0, fill), frame(2, "ens-orders", 0, fill)...) // a replayed duplicate
		_ = c.WriteMessage(websocket.BinaryMessage, both)
		time.Sleep(time.Second)
	}, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	out, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(st.last(t, "POST", "/openapi/ens/v1/activities/subscriptions").Body), &body)
	if acts := body["Arguments"].(map[string]interface{})["Activities"].([]interface{}); len(acts) != 1 || acts[0] != "Orders" {
		t.Fatalf("activities %v", body)
	}
	select {
	case tr := <-out:
		if tr.ID != "74993782:4711" || tr.Symbol != "AAPL.US" || tr.Side != "buy" || tr.Amount != 40 || tr.Price != 240.02 ||
			tr.Filled != 40 || tr.Order != "74993782" || tr.ClientID != "my-ref-1" || tr.Timestamp != 1741014001250 ||
			tr.Cost < 9600.7 || tr.Cost > 9600.9 || tr.State != banexg.OdStatusPartFilled {
			t.Fatalf("trade %+v", tr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no trade")
	}
	select {
	case tr := <-out:
		t.Fatalf("duplicate event delivered: %+v", tr)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestBalanceStream(t *testing.T) {
	exg, _ := newStub(t, nil, func(c *websocket.Conn, r *http.Request, st *stub) {
		st.waitFor("POST", "/openapi/port/v1/balances/subscriptions", 1)
		time.Sleep(subDelay + 100*time.Millisecond)
		_ = c.WriteMessage(websocket.BinaryMessage, frame(1, "balance", 0, `{"CashBalance":9500,"CashAvailableForTrading":8500.5}`))
		time.Sleep(time.Second)
	}, nil)
	out, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := <-out // snapshot
	if b.Total["USD"] != 10000.5 {
		t.Fatalf("snapshot %+v", b)
	}
	select {
	case b = <-out:
		if b.Total["USD"] != 9500 || b.Free["USD"] != 8500.5 || b.Used["USD"] != 999.5 {
			t.Fatalf("delta %+v", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no balance update")
	}
}

func TestControlMessages(t *testing.T) {
	var mu sync.Mutex
	conns := 0
	exg, st := newStub(t, nil, func(c *websocket.Conn, r *http.Request, st *stub) {
		mu.Lock()
		conns++
		n := conns
		mu.Unlock()
		st.waitFor("POST", "/openapi/trade/v1/prices/subscriptions", 1)
		time.Sleep(subDelay + 100*time.Millisecond)
		if n == 1 {
			// reset of one subscription: replaced by a new reference id
			_ = c.WriteMessage(websocket.BinaryMessage, frame(1, "_resetsubscriptions", 0, `{"TargetReferenceIds":["p211-Stock"]}`))
			time.Sleep(600 * time.Millisecond)
			// the user was logged out: the adapter must reconnect
			_ = c.WriteMessage(websocket.BinaryMessage, frame(2, "_disconnect", 0, `[{"ReferenceId":"_disconnect"}]`))
		}
		time.Sleep(time.Second)
	}, nil)
	if _, err := exg.WatchOrderBooks([]string{"AAPL.US"}, 0, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := conns
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	n := conns
	mu.Unlock()
	if n < 2 {
		t.Fatal("no reconnect after _disconnect")
	}
	var refs []string
	st.mu.Lock()
	for _, r := range st.reqs {
		if r.Method == "POST" && r.Path == "/openapi/trade/v1/prices/subscriptions" {
			var b map[string]interface{}
			_ = json.Unmarshal([]byte(r.Body), &b)
			refs = append(refs, b["ReferenceId"].(string)+"/"+toString(b["ReplaceReferenceId"]))
		}
	}
	st.mu.Unlock()
	if len(refs) < 2 || refs[0] != "p211-Stock/" || refs[1] != "p211-Stockg1/p211-Stock" {
		t.Fatalf("subscriptions %v", refs)
	}
}

func toString(v interface{}) string {
	s, _ := v.(string)
	return s
}

func TestReplayHandles(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	exg.WsDecoder = gob.NewDecoder(bytes.NewReader(nil))
	defer func() { exg.WsDecoder = nil }() // Close tears down the replay reader
	out, err := exg.WatchOrderBooks([]string{"AAPL.US"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	dump := func(name string, items ...string) {
		content, _ := json.Marshal(items)
		if err2 := exg.WsReplayFn[name](&banexg.WsLog{Content: string(content)}); err2 != nil {
			t.Fatal(err2)
		}
	}
	dump("saxoSnap", exg.DefAccName, "p211-Stock", `{"Quote":{"Ask":10,"Bid":9}}`)
	b := <-out
	if b.Asks.Price[0] != 10 || b.Bids.Price[0] != 9 {
		t.Fatalf("snapshot %+v %+v", b.Asks, b.Bids)
	}
	raw := frame(5, "p211-Stock", 0, `[{"Quote":{"Ask":11}}]`)
	dump("wsMsg", "wss://x", "spot", exg.DefAccName, "base64:"+base64.StdEncoding.EncodeToString(raw))
	if b = <-out; b.Asks.Price[0] != 11 || b.Bids.Price[0] != 9 {
		t.Fatalf("replayed delta %+v %+v", b.Asks, b.Bids)
	}
}

func TestRateLimitWait(t *testing.T) {
	h := http.Header{}
	h.Set("X-RateLimit-Session-Remaining", "3")
	h.Set("X-RateLimit-Session-Reset", "5")
	h.Set("X-RateLimit-Orders-Remaining", "0")
	h.Set("X-RateLimit-Orders-Reset", "21")
	if secs, ok := rateLimitWait(h); !ok || secs != 21 {
		t.Fatalf("throttled group reset: %d %v", secs, ok)
	}
	if _, ok := rateLimitWait(http.Header{}); ok {
		t.Fatal("no headers must fall back to the default")
	}
}

func TestEditParamsStayOutOfQueriesAndIllegalAmount(t *testing.T) {
	stops := strings.ReplaceAll(banexgtest.Fixture(t, "orders_me.json"), `"Limit"`, `"StopIfTraded"`) // triggerPrice needs a stop order
	exg, st := newStub(t, map[string][2]interface{}{"GET /openapi/port/v1/orders/me": {200, stops}}, nil, nil)
	if _, err := exg.EditOrder("AAPL.US", "74993782", "buy", 150, 0, map[string]interface{}{ParamManualOrder: true, banexg.ParamTriggerPrice: 230.0}); err != nil {
		t.Fatal(err)
	}
	if q := st.last(t, "GET", "/openapi/port/v1/orders/me").Query; strings.Contains(q, "manualOrder") || strings.Contains(q, "triggerPrice") {
		t.Fatalf("order params forwarded to the query: %s", q)
	}
	if body := st.last(t, "PATCH", "/openapi/trade/v2/orders").Body; !strings.Contains(body, `"ManualOrder":true`) {
		t.Fatalf("manual order: %s", body)
	}
	if err := codeError("IllegalAmount", "", errs.CodeOrderRejected); err.Code != errs.CodePrecisionViolation {
		t.Fatalf("IllegalAmount: %v", err)
	}
}
