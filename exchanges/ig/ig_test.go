package ig

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func init() { confirmWait = 0 }

var fixture = banexgtest.Fixture

type recorded = banexgtest.Req

type reply struct {
	status  int
	body    string
	headers map[string]string
}

type stub struct {
	mu     sync.Mutex
	reqs   []recorded
	routes map[string]func(r *recorded) reply
	lsURL  string
}

func (s *stub) find(method, path string) []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []recorded
	for _, r := range s.reqs {
		if r.Method == method && r.Path == path {
			res = append(res, r)
		}
	}
	return res
}

func (s *stub) last(t *testing.T, method, path string) recorded {
	t.Helper()
	rs := s.find(method, path)
	if len(rs) == 0 {
		t.Fatalf("no %s %s request, got %+v", method, path, s.reqs)
	}
	return rs[len(rs)-1]
}

func ok(body string) reply { return reply{status: 200, body: body} }

// newStub serves the fixtures; routes maps "METHOD path" (or "METHOD /confirms/" prefix) to handlers and overrides defaults.
func newStub(t *testing.T, extra map[string]func(r *recorded) reply, opts map[string]interface{}) (*IG, *stub) {
	t.Helper()
	st := &stub{routes: map[string]func(r *recorded) reply{}}
	login := func(name string) func(*recorded) reply {
		return func(r *recorded) reply {
			return reply{status: 200, body: strings.ReplaceAll(fixture(t, name), "__LS__", st.lsURL),
				headers: map[string]string{"CST": "cst-1", "X-SECURITY-TOKEN": "xst-1"}}
		}
	}
	static := func(name string) func(*recorded) reply { return func(*recorded) reply { return ok(fixture(t, name)) } }
	st.routes["POST /session"] = func(r *recorded) reply {
		if r.Header.Get("Version") == "3" {
			return login("login_v3.json")(r)
		}
		return login("login_v2.json")(r)
	}
	st.routes["POST /session/refresh-token"] = static("refresh.json")
	st.routes["GET /accounts"] = static("accounts.json")
	st.routes["GET /markets"] = func(r *recorded) reply {
		switch {
		case strings.Contains(r.Query, "searchTerm"):
			return ok(fixture(t, "search_eurusd.json"))
		case strings.Contains(r.Query, "SNAPSHOT_ONLY"):
			return ok(fixture(t, "markets_snap.json"))
		}
		return ok(fixture(t, "markets_all.json"))
	}
	st.routes["GET /prices/CS.D.EURUSD.CFD.IP"] = static("prices.json")
	st.routes["GET /positions"] = static("positions.json")
	st.routes["GET /workingorders"] = static("workingorders.json")
	for k, v := range extra {
		st.routes[k] = v
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body), Header: r.Header.Clone()}
		st.mu.Lock()
		st.reqs = append(st.reqs, rec)
		st.mu.Unlock()
		h := st.routes[r.Method+" "+r.URL.Path]
		if h == nil {
			for k, v := range st.routes {
				if strings.HasSuffix(k, "/") && strings.HasPrefix(r.Method+" "+r.URL.Path, k) {
					h = v
				}
			}
		}
		rp := reply{status: 404, body: `{"errorCode":"error.test.no-stub"}`}
		if h != nil {
			rp = h(&rec)
		}
		for k, v := range rp.headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rp.status)
		_, _ = w.Write([]byte(rp.body))
	}))
	t.Cleanup(srv.Close)
	options := map[string]interface{}{
		banexg.OptApiKey: "key", OptUsername: "user", banexg.OptPassword: "pw",
		banexg.OptHosts: map[string]string{HostRest: srv.URL},
	}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	exg.RateLimit = 0
	t.Cleanup(func() { _ = exg.Close() })
	return exg, st
}

func confirmRoute(t *testing.T, name string) func(*recorded) reply {
	return func(r *recorded) reply {
		ref := r.Path[strings.LastIndex(r.Path, "/")+1:]
		return ok(strings.ReplaceAll(fixture(t, name), "__REF__", ref))
	}
}

func jsonBody(t *testing.T, r recorded) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(r.Body), &m); err != nil {
		t.Fatalf("body %q: %v", r.Body, err)
	}
	return m
}

func TestSession_V2Headers(t *testing.T) {
	exg, st := newStub(t, nil, nil)
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	login := st.last(t, "POST", "/session")
	if login.Header.Get("X-IG-API-KEY") != "key" || login.Header.Get("Version") != "2" || login.Header.Get("CST") != "" {
		t.Fatalf("login headers %v", login.Header)
	}
	if b := jsonBody(t, login); b["identifier"] != "user" || b["password"] != "pw" {
		t.Fatalf("login body %v", b)
	}
	req := st.last(t, "GET", "/accounts")
	if req.Header.Get("CST") != "cst-1" || req.Header.Get("X-SECURITY-TOKEN") != "xst-1" || req.Header.Get("Version") != "1" {
		t.Fatalf("headers %v", req.Header)
	}
	if _, err := exg.FetchBalance(nil); err != nil || len(st.find("POST", "/session")) != 1 {
		t.Fatalf("session must be reused: %v %d", err, len(st.find("POST", "/session")))
	}
}

func TestSession_V3OAuthRefresh(t *testing.T) {
	exg, st := newStub(t, nil, map[string]interface{}{OptOAuth: true})
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if v := st.last(t, "POST", "/session").Header.Get("Version"); v != "3" {
		t.Fatalf("login version %s", v)
	}
	req := st.last(t, "GET", "/accounts")
	if req.Header.Get("Authorization") != "Bearer acc-1" || req.Header.Get("IG-ACCOUNT-ID") != "ABC12" || req.Header.Get("CST") != "" {
		t.Fatalf("headers %v", req.Header)
	}
	s := exg.session("default")
	s.expire = time.Now().Add(-time.Second) // access token expired
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if b := jsonBody(t, st.last(t, "POST", "/session/refresh-token")); b["refresh_token"] != "ref-1" {
		t.Fatalf("refresh body %v", b)
	}
	if h := st.last(t, "GET", "/accounts").Header.Get("Authorization"); h != "Bearer acc-2" {
		t.Fatalf("refreshed token not used: %s", h)
	}
	if len(st.find("POST", "/session")) != 1 {
		t.Fatal("refresh must not log in again")
	}
}

func TestSession_TokenInvalidRelogin(t *testing.T) {
	calls := 0
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"GET /positions": func(r *recorded) reply {
			if calls++; calls == 1 {
				return reply{status: 401, body: `{"errorCode":"error.security.client-token-invalid"}`}
			}
			return ok(`{"positions":[]}`)
		}}, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(st.find("POST", "/session")); n != 2 || calls != 2 {
		t.Fatalf("logins %d calls %d", n, calls)
	}
}

func TestSession_AccountSwitch(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"PUT /session": func(r *recorded) reply {
			return reply{status: 200, body: `{}`, headers: map[string]string{"X-SECURITY-TOKEN": "xst-2"}}
		}}, map[string]interface{}{banexg.OptUID: "XYZ99"})
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := jsonBody(t, st.last(t, "PUT", "/session")); b["accountId"] != "XYZ99" {
		t.Fatalf("switch body %v", b)
	}
	if st.last(t, "GET", "/accounts").Header.Get("X-SECURITY-TOKEN") != "xst-2" || bal.Total["GBP"] != 1 {
		t.Fatalf("switched account not used: %+v", bal)
	}
}

func TestMapApiError(t *testing.T) {
	cases := []struct {
		api    *banexg.Entry
		status int
		body   string
		code   int
		stale  bool
	}{
		{nil, 401, `{"errorCode":"error.security.invalid-details"}`, errs.CodeUnauthorized, false},
		{nil, 401, `{"errorCode":"error.security.client-token-invalid"}`, errs.CodeUnauthorized, true},
		{nil, 401, `{"errorCode":"error.security.oauth-token-invalid"}`, errs.CodeUnauthorized, true},
		{nil, 403, `{"errorCode":"error.public-api.exceeded-api-key-allowance"}`, errs.CodeRateLimit, false},
		{nil, 403, `{"errorCode":"error.public-api.exceeded-account-trading-allowance"}`, errs.CodeRateLimit, false},
		{nil, 403, `{"errorCode":"error.public-api.exceeded-account-historical-data-allowance"}`, errs.CodeForbidden, false},
		{nil, 403, `{"errorCode":"error.public-api.failure.kyc.required"}`, errs.CodeAccountRestricted, false},
		{nil, 404, `{"errorCode":"error.service.marketdata.instrument.epic.unavailable"}`, errs.CodeSymbolInvalid, false},
		{nil, 404, `{"errorCode":"error.confirms.deal-not-found"}`, errs.CodeOrderNotFound, false},
		{nil, 400, `{"errorCode":"error.invalid.size"}`, errs.CodeParamInvalid, false},
	}
	for _, c := range cases {
		err := mapApiError(c.api, c.status, c.body)
		if err == nil || err.Code != c.code {
			t.Fatalf("%s: got %v want %d", c.body, err, c.code)
		}
		if _, stale := errData(err).(tokenInvalid); stale != c.stale {
			t.Fatalf("%s: stale=%v", c.body, stale)
		}
	}
	if mapApiError(nil, 502, "<html>") != nil {
		t.Fatal("non json errors fall back to the generic mapping")
	}
}

func TestMarkets_SymbolMapping(t *testing.T) {
	exg, _ := newStub(t, nil, map[string]interface{}{OptEpics: []interface{}{"CS.D.EURUSD.CFD.IP"}})
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{ // symbol -> epic
		"EUR/USD":      "CS.D.EURUSD.CFD.IP",
		"EUR/USD#MINI": "CS.D.EURUSD.MINI.IP",
		"USD/JPY":      "CS.D.USDJPY.CFD.IP",
		"US500/USD":    "IX.D.SPTRD.IFD.IP",
		"XAU/USD":      "CS.D.CFDGOLD.CFDGC.IP",
		"AAPL/USD":     "UC.D.AAPL.CASH.IP",
	}
	if len(markets) != len(want) {
		t.Fatalf("markets %d: %v", len(markets), keysOf(markets))
	}
	for sym, epic := range want {
		m := markets[sym]
		if m == nil || m.ID != epic {
			t.Fatalf("%s -> %+v", sym, m)
		}
		if got := exg.MarketByID(epic, banexg.MarketSpot); got != m {
			t.Fatalf("by id %s", epic)
		}
	}
	eur := markets["EUR/USD"]
	if eur.Asset != banexg.AssetForex || eur.Type != banexg.MarketSpot || eur.Base != "EUR" || eur.Quote != "USD" || eur.ContractSize != 10000 {
		t.Fatalf("eur %+v", eur)
	}
	if eur.Precision.Price != 5 || markets["USD/JPY"].Precision.Price != 3 || markets["US500/USD"].Precision.Price != 1 || markets["AAPL/USD"].Precision.Price != 2 {
		t.Fatalf("price decimals %v %v %v %v", eur.Precision.Price, markets["USD/JPY"].Precision.Price, markets["US500/USD"].Precision.Price, markets["AAPL/USD"].Precision.Price)
	}
	if eur.Limits.Amount.Min != 0.5 || eur.Limits.Leverage.Max != 30.03 || markets["US500/USD"].Limits.Leverage.Max != 200 {
		t.Fatalf("limits %+v %+v", eur.Limits.Amount, eur.Limits.Leverage)
	}
	if ms := eur.MarginSpec; ms == nil || ms.InitLong != 0.0333 || ms.InitShort != 0.0333 || ms.Source != banexg.MarginSourceVenue {
		t.Fatalf("margin spec %+v", ms)
	}
	if eur.MarginRate != 0.0333 || eur.Forex == nil || eur.Forex.PipSize != 0.0001 || markets["USD/JPY"].Forex != nil ||
		markets["US500/USD"].Status != banexg.StatusCloseOnly || !markets["US500/USD"].Active || markets["US500/USD"].MarginRate != 0.005 {
		t.Fatalf("spec %v %+v %+v", eur.MarginRate, eur.Forex, markets["US500/USD"])
	}
	if markets["US500/USD"].Asset != banexg.AssetCFD || marketExpiry(eur) != "-" || markets["AAPL/USD"].Active {
		t.Fatalf("cfd %+v", markets["US500/USD"])
	}
	if marketScale(eur) != 10000 || marketScale(markets["US500/USD"]) != 1 {
		t.Fatal("scale")
	}
	mini := markets["EUR/USD#MINI"]
	if mini.Quote != "USD" || mini.ContractSize != 1000 {
		t.Fatalf("mini %+v", mini)
	}
}

func keysOf(m banexg.MarketMap) []string {
	var res []string
	for k := range m {
		res = append(res, k)
	}
	return res
}

func TestMarkets_DefaultSearch(t *testing.T) {
	exg, st := newStub(t, nil, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	searches := 0
	for _, r := range st.find("GET", "/markets") {
		if strings.Contains(r.Query, "searchTerm") {
			searches++
		}
	}
	if searches != len(defaultSearchTerms) {
		t.Fatalf("searches %d", searches)
	}
	if v := st.last(t, "GET", "/markets").Header.Get("Version"); v != "2" {
		t.Fatalf("details version %s", v)
	}
}

func TestTicker_ScalingFactor(t *testing.T) {
	exg, st := newStub(t, nil, nil)
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Bid != 1.12178 || tk.Ask != 1.12186 || tk.High != 1.12301 || tk.Low != 1.11802 {
		t.Fatalf("ticker %+v", tk)
	}
	if tk.Last != (1.12178+1.12186)/2 || tk.Change != 0.0052 ||
		math.Abs(tk.PreviousClose-(tk.Last-0.0052)) > 1e-9 || math.Abs(tk.Percentage-0.0052/tk.PreviousClose*100) > 1e-9 {
		t.Fatalf("last/change %+v", tk)
	}
	var q string
	for _, r := range st.find("GET", "/markets") {
		if strings.Contains(r.Query, "SNAPSHOT_ONLY") {
			q = r.Query
		}
	}
	if !strings.Contains(q, "epics=CS.D.EURUSD.CFD.IP") {
		t.Fatalf("query %q", q)
	}
	ob, err := exg.FetchOrderBook("EUR/USD", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bp, _ := ob.Bids.Level(0); bp != 1.12178 {
		t.Fatalf("bid level %v", bp)
	}
	if ap, _ := ob.Asks.Level(0); ap != 1.12186 {
		t.Fatalf("ask level %v", ap)
	}
}

func TestOHLCV(t *testing.T) {
	exg, st := newStub(t, nil, nil)
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 0, 2, nil)
	if err != nil || len(ks) != 2 {
		t.Fatalf("%v %v", err, ks)
	}
	if ks[0].Time != time.Date(2024, 5, 6, 10, 0, 0, 0, time.UTC).UnixMilli() || ks[0].Time >= ks[1].Time {
		t.Fatalf("times %v", ks)
	}
	if ks[0].Open != 1.07125 || ks[0].High != 1.07266 || ks[0].Low != 1.07105 || ks[0].Close != 1.07206 || ks[0].Volume != 1503 {
		t.Fatalf("mid candle %+v", ks[0])
	}
	req := st.last(t, "GET", "/prices/CS.D.EURUSD.CFD.IP")
	for _, want := range []string{"resolution=HOUR", "max=2", "pageSize=0"} {
		if !strings.Contains(req.Query, want) {
			t.Fatalf("query %q lacks %s", req.Query, want)
		}
	}
	if req.Header.Get("Version") != "3" {
		t.Fatal("prices use v3")
	}
	bids, _ := exg.FetchOHLCV("EUR/USD", "1h", 0, 2, map[string]interface{}{banexg.ParamPriceType: "bid"})
	if bids[0].Open != 1.0712 {
		t.Fatalf("bid candle %+v", bids[0])
	}
	if _, err = exg.FetchOHLCV("EUR/USD", "7m", 0, 2, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("timeframe %v", err)
	}
	since := time.Date(2024, 5, 6, 0, 0, 0, 0, time.UTC).UnixMilli()
	until := time.Date(2024, 5, 7, 0, 0, 0, 0, time.UTC).UnixMilli()
	ks, err = exg.FetchOHLCV("EUR/USD", "1h", since, 1, map[string]interface{}{banexg.ParamUntil: until})
	if err != nil || len(ks) != 1 {
		t.Fatalf("range %v %v", err, ks)
	}
	req = st.last(t, "GET", "/prices/CS.D.EURUSD.CFD.IP")
	if !strings.Contains(req.Query, "from=2024-05-06T00%3A00%3A00") || !strings.Contains(req.Query, "to=2024-05-07T00%3A00%3A00") ||
		!strings.Contains(req.Query, "pageNumber=1") {
		t.Fatalf("range query %q", req.Query)
	}
}

func TestOHLCV_Paging(t *testing.T) {
	page := 0
	exg, _ := newStub(t, map[string]func(*recorded) reply{
		"GET /prices/CS.D.EURUSD.CFD.IP": func(r *recorded) reply {
			page++
			return ok(`{"prices":[{"snapshotTimeUTC":"2024-05-06T1` + string(rune('0'+page)) + `:00:00","openPrice":{"bid":1,"ask":1},"closePrice":{"bid":1,"ask":1},"highPrice":{"bid":1,"ask":1},"lowPrice":{"bid":1,"ask":1},"lastTradedVolume":1}],"metadata":{"pageData":{"totalPages":3}}}`)
		}}, nil)
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 1714953600000, 10, nil)
	if err != nil || len(ks) != 3 || ks[2].Time <= ks[0].Time {
		t.Fatalf("%v %v", err, ks)
	}
}

func TestBalanceAndPositions(t *testing.T) {
	exg, _ := newStub(t, nil, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bal.Total["GBP"] != 9450 || bal.Used["GBP"] != 100 || bal.Free["GBP"] != 9350 || bal.Assets["GBP"].UPol != -50 ||
		bal.Assets["GBP"].Equity != 9450 || bal.Assets["GBP"].Margin != 100 || bal.Assets["GBP"].MarginFree != 9350 {
		t.Fatalf("balance %+v", bal)
	}
	ps, err := exg.FetchPositions(nil, nil)
	if err != nil || len(ps) != 2 {
		t.Fatalf("%v %v", err, ps)
	}
	long, short := ps[0], ps[1]
	if long.ID != "DIAAAAA1" || long.Symbol != "EUR/USD" || long.Side != banexg.PosSideLong || long.Contracts != 2 || long.EntryPrice != 1.07123 || !long.Hedged {
		t.Fatalf("long %+v", long)
	}
	if long.MarkPrice != 1.07204 || short.Side != banexg.PosSideShort || short.MarkPrice != 1.07212 {
		t.Fatalf("mark %v %v", long.MarkPrice, short.MarkPrice)
	}
	if long.StopLossPrice != 1.06 || long.TakeProfitPrice != 0 || long.OpenTime != long.TimeStamp {
		t.Fatalf("protect %+v", long)
	}
	if long.TimeStamp != time.Date(2024, 5, 6, 9, 15, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("created %d", long.TimeStamp)
	}
	one, _ := exg.FetchPositions([]string{"USD/JPY"}, nil)
	if len(one) != 0 {
		t.Fatalf("symbol filter %v", one)
	}
}

func TestCreateOrder_MarketFlow(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return ok(`{"dealReference":"` + jsonBodyRef(r) + `"}`) },
		"GET /confirms/":      confirmRoute(t, "confirm_filled.json"),
	}, nil)
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1.234, 0, map[string]interface{}{
		banexg.ParamTakeProfitPrice: 1.08, banexg.ParamClientOrderId: "my_ref-1"})
	if err != nil {
		t.Fatal(err)
	}
	req := st.last(t, "POST", "/positions/otc")
	b := jsonBody(t, req)
	if req.Header.Get("Version") != "2" || req.Header.Get("_method") != "" {
		t.Fatalf("headers %v", req.Header)
	}
	want := map[string]interface{}{"epic": "CS.D.EURUSD.CFD.IP", "expiry": "-", "direction": "BUY", "size": 1.23, "orderType": "MARKET",
		"currencyCode": "USD", "forceOpen": true, "guaranteedStop": false, "limitLevel": 1.08, "dealReference": "my_ref-1",
		"timeInForce": "EXECUTE_AND_ELIMINATE"}
	for k, v := range want {
		if b[k] != v {
			t.Fatalf("body[%s] = %v want %v (%v)", k, b[k], v, b)
		}
	}
	if _, has := b["level"]; has {
		t.Fatal("market orders carry no level")
	}
	if od.ID != "DIAAAAB1" || od.ClientOrderID != "my_ref-1" || od.Status != banexg.OdStatusFilled || od.Filled != 1 || od.Average != 1.07125 ||
		od.Side != banexg.OdSideBuy || od.Symbol != "EUR/USD" || od.TakeProfitPrice != 1.08 {
		t.Fatalf("order %+v", od)
	}
	// without stops IG nets: forceOpen false
	if _, err = exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideSell, 1, 0, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}); err != nil {
		t.Fatal(err)
	}
	b = jsonBody(t, st.last(t, "POST", "/positions/otc"))
	if b["forceOpen"] != false || b["direction"] != "SELL" || b["timeInForce"] != "FILL_OR_KILL" {
		t.Fatalf("body %v", b)
	}
	if ref, _ := b["dealReference"].(string); !refRe.MatchString(ref) || len(ref) != 22 {
		t.Fatalf("generated dealReference %q", ref)
	}
}

func jsonBodyRef(r *recorded) string {
	var b map[string]interface{}
	_ = json.Unmarshal([]byte(r.Body), &b)
	s, _ := b["dealReference"].(string)
	return s
}

func TestCreateOrder_ConfirmRetriesAndReject(t *testing.T) {
	tries := 0
	exg, _ := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return ok(`{"dealReference":"R1"}`) },
		"GET /confirms/": func(r *recorded) reply {
			if tries++; tries < 3 {
				return reply{status: 404, body: `{"errorCode":"error.confirms.deal-not-found"}`}
			}
			return confirmRoute(t, "confirm_reject.json")(r)
		}}, nil)
	_, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds || tries != 3 {
		t.Fatalf("err %v tries %d", err, tries)
	}
}

func TestCreateOrder_LostResponseRecoveredByReference(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return reply{status: 500, body: "gateway"} },
		"GET /confirms/":      confirmRoute(t, "confirm_filled.json"),
	}, nil)
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil)
	if err != nil || od.ID != "DIAAAAB1" {
		t.Fatalf("%v %+v", err, od)
	}
	if n := len(st.find("POST", "/positions/otc")); n != 1 {
		t.Fatalf("trading requests are never retried, got %d", n)
	}
	sent := jsonBodyRef(&recorded{Body: st.last(t, "POST", "/positions/otc").Body})
	if got := st.reqs[len(st.reqs)-1].Path; got != "/confirms/"+sent {
		t.Fatalf("confirmation must use our reference %q, got %s", sent, got)
	}
}

func TestCreateOrder_UnknownOutcome(t *testing.T) {
	exg, _ := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return reply{status: 500, body: "gateway"} },
		"GET /confirms/": func(r *recorded) reply {
			return reply{status: 404, body: `{"errorCode":"error.confirms.deal-not-found"}`}
		},
	}, nil)
	_, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil)
	if err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("err %v", err)
	}
}

func TestCreateOrder_WorkingOrder(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /workingorders/otc": func(r *recorded) reply { return ok(`{"dealReference":"` + jsonBodyRef(r) + `"}`) },
		"GET /confirms/":          confirmRoute(t, "confirm_working.json"),
	}, nil)
	gtd := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli()
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeStopMarket, banexg.OdSideBuy, 1, 1.05, map[string]interface{}{
		banexg.ParamGoodTillDate: gtd, banexg.ParamStopLossDistance: 0.002})
	if err != nil {
		t.Fatal(err)
	}
	b := jsonBody(t, st.last(t, "POST", "/workingorders/otc"))
	want := map[string]interface{}{"type": "STOP", "level": 1.05, "timeInForce": "GOOD_TILL_DATE", "goodTillDate": "2030/01/02 03:04:05",
		"forceOpen": true, "stopDistance": 0.002, "size": 1.0, "epic": "CS.D.EURUSD.CFD.IP"}
	for k, v := range want {
		if b[k] != v {
			t.Fatalf("body[%s] = %v want %v", k, b[k], v)
		}
	}
	if od.ID != "DIAAAAW2" || od.Status != banexg.OdStatusOpen || od.Type != banexg.OdTypeStopMarket || od.TriggerPrice != 1.05 || od.Remaining != 1 {
		t.Fatalf("order %+v", od)
	}
	for _, bad := range []struct{ typ string }{{banexg.OdTypeStopLimit}, {banexg.OdTypeTrailingStopMarket}} {
		if _, err = exg.CreateOrder("EUR/USD", bad.typ, banexg.OdSideBuy, 1, 1.05, nil); err == nil || err.Code != errs.CodeNotSupport {
			t.Fatalf("%s: %v", bad.typ, err)
		}
	}
	if _, err = exg.CreateOrder("EUR/USD", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 0, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("limit without price: %v", err)
	}
	if _, err = exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 0.1, 0, nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("below the minimum size: %v", err)
	}
	if _, err = exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, map[string]interface{}{banexg.ParamClientOrderId: "bad ref!"}); err == nil {
		t.Fatal("invalid dealReference must be rejected")
	}
}

func TestCreateOrder_ReduceOnly(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return ok(`{"dealReference":"R2"}`) },
		"GET /confirms/":      confirmRoute(t, "confirm_filled.json"),
	}, nil)
	// opposite exposure of a sell is the 2.0 long deal
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideSell, 2, 0, map[string]interface{}{banexg.ParamReduceOnly: true}); err != nil {
		t.Fatal(err)
	}
	if b := jsonBody(t, st.last(t, "POST", "/positions/otc")); b["forceOpen"] != false {
		t.Fatalf("reduce only must not force open: %v", b)
	}
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideSell, 2.5, 0, map[string]interface{}{banexg.ParamReduceOnly: true}); err == nil ||
		err.Code != errs.CodeReduceOnlyRejected {
		t.Fatalf("exceeding exposure: %v", err)
	}
	if n := len(st.find("POST", "/positions/otc")); n != 1 {
		t.Fatalf("rejected order must not be sent: %d", n)
	}
}

func TestClosePositionByDealID(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return ok(`{"dealReference":"C1"}`) },
		"GET /confirms/":      confirmRoute(t, "confirm_filled.json"),
	}, nil)
	_, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideSell, 1, 0, map[string]interface{}{
		banexg.ParamReduceOnly: true, banexg.ParamPositionId: "DIAAAAA1"})
	if err != nil {
		t.Fatal(err)
	}
	req := st.last(t, "POST", "/positions/otc")
	b := jsonBody(t, req)
	if req.Header.Get("_method") != "DELETE" || req.Header.Get("Version") != "1" {
		t.Fatalf("close is a POST with _method DELETE v1: %v", req.Header)
	}
	if b["dealId"] != "DIAAAAA1" || b["direction"] != "SELL" || b["orderType"] != "MARKET" || b["size"] != 1.0 || b["epic"] != nil {
		t.Fatalf("body %v", b)
	}
}

func TestCancelAndEditOrder(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"DELETE /workingorders/otc/DIAAAAW1": func(r *recorded) reply { return ok(`{"dealReference":"D1"}`) },
		"PUT /workingorders/otc/DIAAAAW1":    func(r *recorded) reply { return ok(`{"dealReference":"E1"}`) },
		"GET /confirms/D1":                   confirmRoute(t, "confirm_deleted.json"),
		"GET /confirms/E1":                   confirmRoute(t, "confirm_working.json"),
	}, nil)
	od, err := exg.CancelOrder("DIAAAAW1", "EUR/USD", nil)
	if err != nil || od.Status != banexg.OdStatusCanceled || od.ID != "DIAAAAW1" {
		t.Fatalf("%v %+v", err, od)
	}
	if st.last(t, "DELETE", "/workingorders/otc/DIAAAAW1").Header.Get("Version") != "2" {
		t.Fatal("version")
	}
	if _, err = exg.EditOrder("EUR/USD", "DIAAAAW1", "", 0, 1.049, nil); err != nil {
		t.Fatal(err)
	}
	b := jsonBody(t, st.last(t, "PUT", "/workingorders/otc/DIAAAAW1"))
	if b["level"] != 1.049 || b["type"] != "LIMIT" || b["timeInForce"] != "GOOD_TILL_DATE" || b["goodTillDate"] != "2024/06/01 12:00:00" || b["stopDistance"] != 20.0 {
		t.Fatalf("edit body keeps the current order: %v", b)
	}
	if _, err = exg.EditOrder("EUR/USD", "DIAAAAW1", "", 3, 0, nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("size change: %v", err)
	}
	if _, err = exg.EditOrder("EUR/USD", "NOPE", "", 0, 1, nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("unknown order: %v", err)
	}
}

func TestFetchOrders(t *testing.T) {
	exg, _ := newStub(t, map[string]func(*recorded) reply{
		"GET /confirms/": func(r *recorded) reply {
			return reply{status: 404, body: `{"errorCode":"error.confirms.deal-not-found"}`}
		},
	}, nil)
	open, err := exg.FetchOpenOrders("EUR/USD", 0, 0, nil)
	if err != nil || len(open) != 1 {
		t.Fatalf("%v %v", err, open)
	}
	o := open[0]
	if o.ID != "DIAAAAW1" || o.Type != banexg.OdTypeLimit || o.Price != 1.05 || o.Amount != 1.5 || o.Status != banexg.OdStatusOpen || o.Side != banexg.OdSideBuy ||
		o.Timestamp != time.Date(2024, 5, 6, 9, 30, 0, 0, time.UTC).UnixMilli() ||
		o.ExpireTime != time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("working order %+v", o)
	}
	if none, _ := exg.FetchOpenOrders("USD/JPY", 0, 0, nil); len(none) != 0 {
		t.Fatalf("filter %v", none)
	}
	got, err := exg.FetchOrder("EUR/USD", "DIAAAAW1", nil)
	if err != nil || got.Status != banexg.OdStatusOpen {
		t.Fatalf("%v %+v", err, got)
	}
	pos, err := exg.FetchOrder("EUR/USD", "DIAAAAA1", nil)
	if err != nil || pos.Status != banexg.OdStatusFilled || pos.Filled != 2 || pos.Average != 1.07123 {
		t.Fatalf("%v %+v", err, pos)
	}
	if _, err = exg.FetchOrder("EUR/USD", "GONE", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing: %v", err)
	}
}

func TestEditPosition(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"PUT /positions/otc/DIAAAAA1": func(r *recorded) reply { return ok(`{"dealReference":"P1"}`) },
		"GET /confirms/P1":            confirmRoute(t, "confirm_filled.json"),
	}, nil)
	if _, err := exg.EditPosition("EUR/USD", "DIAAAAA1", map[string]interface{}{banexg.ParamStopLossPrice: 1.06, banexg.ParamTakeProfitPrice: 1.09}); err != nil {
		t.Fatal(err)
	}
	b := jsonBody(t, st.last(t, "PUT", "/positions/otc/DIAAAAA1"))
	if b["stopLevel"] != 1.06 || b["limitLevel"] != 1.09 {
		t.Fatalf("body %v", b)
	}
	if _, err := exg.EditPosition("EUR/USD", "DIAAAAA1", nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("empty edit: %v", err)
	}
}

func TestNoTradeBlocksRiskyCalls(t *testing.T) {
	exg, st := newStub(t, nil, map[string]interface{}{banexg.OptNoTrade: true})
	_, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil)
	if err == nil || err.Code != errs.CodeNoTrade || len(st.find("POST", "/positions/otc")) != 0 {
		t.Fatalf("err %v", err)
	}
}

func TestMissingCredentials(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchBalance(nil); err == nil {
		t.Fatal("login needs the identifier and password")
	}
}

func TestClientOrderID(t *testing.T) {
	exg, _ := newStub(t, nil, nil)
	id, has := banexg.BuildClientOrderID(exg, "bot", 42, "", true)
	if !has || !refRe.MatchString(id) {
		t.Fatalf("id %q", id)
	}
}

func TestLogin_EncryptedPassword(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"GET /session/encryptionKey": func(*recorded) reply {
			return ok(`{"encryptionKey":"` + base64.StdEncoding.EncodeToString(der) + `","timeStamp":1714990000123}`)
		}}, map[string]interface{}{OptEncrypt: true})
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	b := jsonBody(t, st.last(t, "POST", "/session"))
	if b["encryptedPassword"] != true || b["identifier"] != "user" {
		t.Fatalf("login body %v", b)
	}
	raw, _ := base64.StdEncoding.DecodeString(b["password"].(string))
	plain, err := rsa.DecryptPKCS1v15(nil, key, raw)
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := base64.StdEncoding.DecodeString(string(plain))
	if string(msg) != "pw|1714990000123" {
		t.Fatalf("plain %q", msg)
	}
}

func TestHostsByEnv(t *testing.T) {
	cases := map[string]string{"": "https://api.ig.com/gateway/deal", "test": "https://demo-api.ig.com/gateway/deal",
		"demo": "https://demo-api.ig.com/gateway/deal"}
	for env, want := range cases {
		exg, err := New(map[string]interface{}{banexg.OptEnv: env})
		if err != nil {
			t.Fatal(err)
		}
		if got := exg.GetHost(HostRest); got != want {
			t.Fatalf("env %q host %s", env, got)
		}
	}
}

func TestPositionOrderAlwaysSendsTrailingStop(t *testing.T) {
	exg, st := newStub(t, map[string]func(*recorded) reply{
		"POST /positions/otc": func(r *recorded) reply { return ok(`{"dealReference":"T1"}`) },
		"GET /confirms/":      confirmRoute(t, "confirm_filled.json"),
	}, nil)
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, map[string]interface{}{
		banexg.ParamStopLossDistance: 0.002, banexg.ParamTrailing: true, banexg.ParamTrailingStep: 0.0005}); err != nil {
		t.Fatal(err)
	}
	b := jsonBody(t, st.last(t, "POST", "/positions/otc"))
	if b["trailingStop"] != true || b["trailingStopIncrement"] != 0.0005 || b["stopDistance"] != 0.002 || b["forceOpen"] != true {
		t.Fatalf("trailing body %v", b)
	}
	if _, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil); err != nil {
		t.Fatal(err)
	}
	if b = jsonBody(t, st.last(t, "POST", "/positions/otc")); b["trailingStop"] != false {
		t.Fatalf("body %v", b)
	}
}

func TestParseTime(t *testing.T) {
	want := time.Date(2024, 5, 6, 9, 15, 7, 123e6, time.UTC).UnixMilli()
	for _, in := range []string{"2024/05/06 09:15:07:123", "2024-05-06T09:15:07.123", "2024-05-06T09:15:07.123Z"} {
		if got := parseTime(in); got != want {
			t.Fatalf("%s -> %d want %d", in, got, want)
		}
	}
	if parseTime("2024/05/06 09:15:07") != want-123 || parseTime("2024-05-06T09:15") == 0 || parseTime("") != 0 || parseTime("junk") != 0 {
		t.Fatal("seconds / minutes / empty / junk")
	}
}
