package databento

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// The samples in testdata/ are written after the DBN JSON encoding (64 bit integers as strings, prices in 1e-9
// units, null price i64::MAX) and the error bodies of the official clients' tests; no real Databento response
// was available without a key.

var testdata = banexgtest.Fixture

type recorded struct {
	Method, Path string
	Query, Form  url.Values
	Header       http.Header
}

// routes maps an endpoint path to a body, {status, body}, or a func(form) body.
type routes map[string]interface{}

func newExg(t *testing.T, opts map[string]interface{}) *Databento {
	t.Helper()
	o := map[string]interface{}{banexg.OptApiKey: "db-test-key", banexg.OptProxy: "no", banexg.OptMinIntervalMs: int64(1)}
	for k, v := range opts {
		o[k] = v
	}
	exg, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

func stubExg(t *testing.T, r routes, opts map[string]interface{}) (*Databento, *[]recorded) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_ = req.ParseForm()
		rec := recorded{req.Method, req.URL.Path, req.URL.Query(), req.PostForm, req.Header.Clone()}
		mu.Lock()
		reqs = append(reqs, rec)
		mu.Unlock()
		status, out := 404, `{"detail":"no stub"}`
		switch v := r[req.URL.Path].(type) {
		case string:
			status, out = 200, v
		case [2]interface{}:
			status, out = v[0].(int), v[1].(string)
		case func(url.Values) string:
			status, out = 200, v(rec.Form)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	exg := newExg(t, opts)
	exg.Hosts.Prod[HostRest] = srv.URL + "/v0"
	return exg, &reqs
}

func ranges(t *testing.T) routes {
	return routes{"/v0/metadata.get_dataset_range": testdata(t, "dataset_range.json")}
}

func (r recorded) isRange() bool { return strings.HasSuffix(r.Path, "get_range") }

func rangeReqs(reqs *[]recorded) []recorded {
	var res []recorded
	for _, r := range *reqs {
		if r.isRange() {
			res = append(res, r)
		}
	}
	return res
}

func TestOHLCV_SignAndParse(t *testing.T) {
	r := ranges(t)
	r["/v0/timeseries.get_range"] = testdata(t, "ohlcv_1m.jsonl")
	exg, reqs := stubExg(t, r, nil)
	klines, err := exg.FetchOHLCV("ESZ8", "1m", 1796394000000, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	// the record with a null open (i64::MAX) is skipped, not turned into 9.2e9
	if len(klines) != 3 {
		t.Fatalf("klines: %d", len(klines))
	}
	k := klines[0]
	if k.Time != 1796394600000 || k.Open != 5000.25 || k.High != 5001.5 || k.Low != 4999.75 || k.Close != 5001 || k.Volume != 1234 {
		t.Fatalf("kline: %+v", k)
	}
	rq := rangeReqs(reqs)
	if len(rq) != 1 {
		t.Fatalf("requests: %+v", *reqs)
	}
	q := rq[0]
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("db-test-key:"))
	if q.Method != "POST" || q.Header.Get("Authorization") != want {
		t.Fatalf("auth: %v %q", q.Method, q.Header.Get("Authorization"))
	}
	if ct := q.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
		t.Fatalf("content type %q", ct)
	}
	for k, v := range map[string]string{"dataset": "GLBX.MDP3", "schema": "ohlcv-1m", "encoding": "json", "stype_in": "raw_symbol",
		"stype_out": "instrument_id", "symbols": "ESZ8", "start": "1796394000000000000", "end": "1796677200000000000"} {
		if q.Form.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Form.Get(k), v)
		}
	}
	if strings.Contains(q.Path+q.Query.Encode(), "db-test-key") {
		t.Error("key leaked into the url")
	}
}

func TestOHLCV_LatestWidensAndClips(t *testing.T) {
	r := ranges(t)
	n := 0
	r["/v0/timeseries.get_range"] = func(f url.Values) string {
		n++
		if n == 1 {
			return "" // nothing in the first window
		}
		return testdata(t, "ohlcv_1m.jsonl")
	}
	exg, reqs := stubExg(t, r, nil)
	klines, err := exg.FetchOHLCV("ES.c.0", "1m", 0, 2, map[string]interface{}{banexg.ParamUntil: int64(1796394840000)})
	if err != nil {
		t.Fatal(err)
	}
	if len(klines) != 2 || klines[1].Close != 5003 || klines[0].Time >= klines[1].Time {
		t.Fatalf("klines: %+v", klines)
	}
	rq := rangeReqs(reqs)
	if len(rq) != 2 {
		t.Fatalf("expected one widening, got %d requests", len(rq))
	}
	if rq[0].Form.Get("stype_in") != "continuous" || rq[0].Form.Get("symbols") != "ES.c.0" {
		t.Fatalf("symbology: %v", rq[0].Form)
	}
	// until is inclusive: end = until + 1 ms
	if rq[0].Form.Get("end") != "1796394840001000000" {
		t.Fatalf("end: %s", rq[0].Form.Get("end"))
	}
	// 2 bars of 1m * 1.5 = 3 minutes, then tripled
	if rq[0].Form.Get("start") != "1796394660001000000" && rq[0].Form.Get("start") != "1796394660000000000" {
		t.Logf("first window start %s", rq[0].Form.Get("start"))
	}
	s0, s1 := rq[0].Form.Get("start"), rq[1].Form.Get("start")
	if !(s1 < s0) {
		t.Fatalf("second window must start earlier: %s %s", s0, s1)
	}
}

func TestOHLCV_OutOfRange(t *testing.T) {
	exg, reqs := stubExg(t, ranges(t), nil)
	// since after the end of the available ohlcv-1m data (2026-12-07T21:00Z): no billed request
	klines, err := exg.FetchOHLCV("ESZ8", "1m", 1796680800000+3600*1000, 10, nil)
	if err != nil || len(klines) != 0 || len(rangeReqs(reqs)) != 0 {
		t.Fatalf("%v %v %v", klines, err, *reqs)
	}
	if _, err = exg.FetchOHLCV("ESZ8", "5m", 0, 10, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("timeframe: %v", err)
	}
}

func TestSymbols(t *testing.T) {
	exg := newExg(t, nil)
	for sym, want := range map[string][2]string{
		"ES.c.0": {"continuous", "ES.c.0"},
		"cl.N.1": {"continuous", "CL.n.1"},
		"ESZ8":   {"raw_symbol", "ESZ8"},
		"ES2612": {"raw_symbol", "ESZ6,ESZ26"},
		"6E2603": {"raw_symbol", "6EH6,6EH26"},
		"ES2613": {"raw_symbol", "ES2613"}, // month 13 is not a contract month: passed on as is
		"ESZ26":  {"raw_symbol", "ESZ26"},
		"NGN25":  {"raw_symbol", "NGN25"},
		" esh9 ": {"raw_symbol", "ESH9"},
	} {
		if st, s := exg.querySyms(sym); st != want[0] || s != want[1] {
			t.Errorf("%s -> %s %s, want %v", sym, st, s, want)
		}
	}
}

func TestMarkets(t *testing.T) {
	r := ranges(t)
	r["/v0/timeseries.get_range"] = testdata(t, "definition.jsonl")
	exg, reqs := stubExg(t, r, map[string]interface{}{banexg.OptProducts: []string{"es"}})
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	// the spread, the option and (listed but expired) ESZ4 are not usable: spread/option are skipped, ESZ4 inactive
	if len(mars) != 3 || mars["ES9812"] == nil || mars["ES9903"] == nil || mars["ES2412"] == nil {
		t.Fatalf("markets: %v", mars)
	}
	m := mars["ES9812"]
	if m.ID != "ESZ8" || m.Base != "ES" || m.Quote != "USD" || m.ExgReal != "XCME" || m.Asset != banexg.AssetFuture || !m.Future ||
		m.Type != banexg.MarketLinear || m.TimeZone != "America/Chicago" || !m.Active {
		t.Fatalf("market: %+v", m)
	}
	// the later definition (tick 0.25, tick value 12.5) replaces the earlier one (0.5, 25)
	if m.Precision.Price != 0.25 || m.ContractSize != 50 || m.Expiry != 4069751400000 || m.Limits.Price.Max != 5500 || m.Limits.Price.Min != 4500 {
		t.Fatalf("specs: %+v %+v", m, m.Precision)
	}
	// underlying and delivery month come from asset and maturity_year/month; min_lot_size is the minimum amount
	if m.Product != "ES" || m.Rules == nil || m.Rules.PriceLimit != banexg.TriYes || m.Underlying != "ES" || m.Futures == nil || m.Futures.DeliveryMonth != 209812 || m.Limits.Amount.Min != 1 {
		t.Fatalf("fields: %+v %+v", m, m.Futures)
	}
	if h9 := mars["ES9903"]; h9.Futures.DeliveryMonth != 209903 || h9.Limits.Amount.Min != 5 {
		t.Fatalf("ESH9: %+v %+v", h9, h9.Futures)
	}
	if mars["ES2412"].Active {
		t.Error("expired contract must be inactive")
	}
	rq := rangeReqs(reqs)[0]
	if rq.Form.Get("stype_in") != "parent" || rq.Form.Get("symbols") != "ES.FUT" || rq.Form.Get("schema") != "definition" {
		t.Fatalf("request: %v", rq.Form)
	}
	if got, _ := exg.MapMarket("ESZ8", 2098); got == nil || got.Symbol != "ES9812" {
		t.Fatalf("MapMarket: %v", got)
	}
	if _, err = newExg(t, nil).LoadMarkets(true, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("Products required: %v", err)
	}
}

func TestContracts(t *testing.T) {
	r := ranges(t)
	r["/v0/timeseries.get_range"] = testdata(t, "definition.jsonl")
	r["/v0/symbology.resolve"] = func(f url.Values) string {
		return strings.ReplaceAll(testdata(t, "resolve.json"), "ES.v.0", f.Get("symbols"))
	}
	exg, reqs := stubExg(t, r, nil)
	list, err := exg.FetchContracts("es", nil)
	if err != nil || len(list) != 2 || list[0].Symbol != "ES9812" || list[1].Symbol != "ES9903" {
		t.Fatalf("contracts: %v %v", list, err)
	}
	main, err := exg.FetchMainContract("ES", nil)
	if err != nil || main.Symbol != "ES9812" {
		t.Fatalf("main: %v %v", main, err)
	}
	var res recorded
	for _, q := range *reqs {
		if strings.HasSuffix(q.Path, "symbology.resolve") {
			res = q
		}
	}
	if res.Form.Get("symbols") != "ES.v.0" || res.Form.Get("stype_in") != "continuous" || res.Form.Get("start_date") != "2026-12-04" ||
		res.Form.Get("end_date") != "2026-12-08" {
		t.Fatalf("resolve: %v", res.Form)
	}
	if _, err = exg.FetchMainContract("ES", map[string]interface{}{ParamRule: RuleOpenInterest}); err != nil {
		t.Fatal(err)
	}
	if last := (*reqs)[len(*reqs)-1]; last.Form.Get("symbols") != "ES.n.0" {
		t.Fatalf("rule: %v", last.Form)
	}
}

func TestSettlements(t *testing.T) {
	r := ranges(t)
	r["/v0/metadata.get_dataset_range"] = testdata(t, "dataset_range.json")
	r["/v0/timeseries.get_range"] = testdata(t, "statistics.jsonl")
	exg, reqs := stubExg(t, r, nil)
	got, err := exg.FetchSettlements("ESZ8", 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 12-03 settle 4990 + OI; 12-04 last revision 5001.25 + OI; 12-05 settle deleted and OI undefined -> omitted;
	// 12-06 OI only; the upper limit and cleared volume records are ignored
	if len(got) != 3 {
		t.Fatalf("settlements: %+v", got)
	}
	want := []banexg.Settlement{
		{Symbol: "ESZ8", Time: 1796256000000, Price: 4990, OpenInterest: 2100000},
		{Symbol: "ESZ8", Time: 1796342400000, Price: 5001.25, OpenInterest: 2200000},
		{Symbol: "ESZ8", Time: 1796515200000, Price: 0, OpenInterest: 2250000},
	}
	for i, w := range want {
		if *got[i] != w {
			t.Errorf("day %d: %+v, want %+v", i, *got[i], w)
		}
	}
	if rq := rangeReqs(reqs)[0]; rq.Form.Get("schema") != "statistics" {
		t.Fatalf("request: %v", rq.Form)
	}
	got, err = exg.FetchSettlements("ESZ8", 1796342400000, 1, nil)
	if err != nil || len(got) != 1 || got[0].Price != 5001.25 {
		t.Fatalf("since/limit: %+v %v", got, err)
	}
}

func TestErrors(t *testing.T) {
	r := ranges(t)
	r["/v0/timeseries.get_range"] = [2]interface{}{422, testdata(t, "error_422.json")}
	exg, _ := stubExg(t, r, nil)
	_, err := exg.FetchOHLCV("ESZ8", "1m", 1796394000000, 0, nil)
	if err == nil || err.Code != errs.CodeParamInvalid || !strings.Contains(err.Short(), "data_start_before_available_start") {
		t.Fatalf("422: %v", err)
	}
	for _, c := range []struct {
		status int
		body   string
		code   int
	}{
		{401, testdata(t, "error_auth.json"), errs.CodeAccKeyError},
		{402, `{"detail":"payment"}`, errs.CodeForbidden},
		{403, `{"detail":"no entitlement"}`, errs.CodeForbidden},
		{404, `not json`, errs.CodeDataNotFound},
		{422, `{"detail":{"case":"symbology_invalid_request","message":"None of the symbols could be resolved."}}`, errs.CodeSymbolInvalid},
		{429, `{"detail":"slow down"}`, errs.CodeRateLimit},
	} {
		if e := mapApiError(nil, c.status, c.body); e == nil || e.Code != c.code {
			t.Errorf("%d: %v, want code %d", c.status, e, c.code)
		}
	}
	if e := mapApiError(nil, 503, ""); e != nil {
		t.Errorf("503 is left to the shared mapping: %v", e)
	}
}

func TestMetadata(t *testing.T) {
	r := ranges(t)
	r["/v0/metadata.get_cost"] = `0.4725`
	exg, reqs := stubExg(t, r, nil)
	rng, err := exg.FetchDatasetRange(nil)
	if err != nil || rng.Start != 1275782400000 || rng.End != 1796688000000 || rng.Schemas["ohlcv-1m"][1] != 1796677200000 {
		t.Fatalf("range: %+v %v", rng, err)
	}
	if q := (*reqs)[0]; q.Method != "GET" || q.Query.Get("dataset") != "GLBX.MDP3" {
		t.Fatalf("range request: %+v", q)
	}
	cost, err := exg.EstimateCost("ES.c.0", "1m", 1796394000000, 1796397600000, nil)
	if err != nil || cost != 0.4725 {
		t.Fatalf("cost: %v %v", cost, err)
	}
	if q := (*reqs)[len(*reqs)-1]; q.Form.Get("schema") != "ohlcv-1m" || q.Form.Get("stype_in") != "continuous" || q.Form.Get("end") != "1796397600000000000" || q.Form.Get("stype_out") != "instrument_id" {
		t.Fatalf("cost request: %v", q.Form)
	}
}

func TestNoCredentials(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchDatasetRange(nil); err == nil {
		t.Fatal("a request without key must fail before the network")
	}
}

func TestPointValueExact(t *testing.T) {
	// 6E: tick 0.00005, tick value 6.25 USD; the float quotient 6.25/0.00005 is not exactly 125000
	r := &defRec{MinPriceIncrement: "50000", MinPriceIncrementAmt: "6250000000", RawSymbol: "6EZ8", Asset: "6E",
		InstrumentClass: "F", MaturityYear: 2098, MaturityMonth: 12, Exchange: "XCME"}
	m := buildMarket(r, nil, 0)
	if m == nil || m.ContractSize != 125000 || m.Precision.Price != 0.00005 || m.Symbol != "6E9812" || m.Quote != "USD" {
		t.Fatalf("%+v", m)
	}
}

// dataset and products separate the markets cache through MarketsKey; Name stays stable
func TestMarketsKeyByOptions(t *testing.T) {
	keys := map[string]bool{}
	for _, opts := range []map[string]interface{}{
		{}, {banexg.OptProducts: []string{"es", "nq"}}, {banexg.OptFeed: "XNAS.ITCH"},
	} {
		exg, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		if exg.Name != "Databento" {
			t.Fatalf("Name must stay stable, got %q", exg.Name)
		}
		keys[exg.MarketsKey] = true
	}
	if len(keys) != 3 {
		t.Fatalf("each catalog needs its own MarketsKey: %v", keys)
	}
}
