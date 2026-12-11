package eodhd

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var testdata = banexgtest.Fixture

type recorded struct {
	Path   string
	Query  url.Values
	Header http.Header
}

// stub answers by path: a value is the body, {status, body} or func(url.Values) string.
type stub map[string]interface{}

func stubServer(t *testing.T, routes stub, opts map[string]interface{}) (*EODHD, *[]recorded) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, recorded{r.URL.Path, r.URL.Query(), r.Header.Clone()})
		mu.Unlock()
		status, out := 404, "Not Found"
		switch v := routes[r.URL.Path].(type) {
		case string:
			status, out = 200, v
		case [2]interface{}:
			status, out = v[0].(int), v[1].(string)
		case func(url.Values) string:
			status, out = 200, v(r.URL.Query())
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	o := map[string]interface{}{banexg.OptApiKey: "tok", banexg.OptProxy: "no", banexg.OptMinIntervalMs: int64(1)}
	for k, v := range opts {
		o[k] = v
	}
	exg, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostMain] = srv.URL
	return exg, &reqs
}

func lastReq(reqs *[]recorded) recorded { return (*reqs)[len(*reqs)-1] }

func ny(date string) int64 { return banexg.DateMS(date, locOf("AAPL.US")) }

func TestSymbolMapping(t *testing.T) {
	cases := [][2]string{{"AAPL.US", "AAPL.US"}, {"600519.SH", "600519.SHG"}, {"000001.SZ", "000001.SHE"}, {"7203.JP", "7203.TSE"},
		{"0700.HK", "0700.HK"}, {"VOD.GB", "VOD.LSE"}, {"RY.CA", "RY.TO"}, {"SAP.DE", "SAP.XETRA"}, {"BRK-B.US", "BRK-B.US"},
		{"EURUSD.FOREX", "EURUSD.FOREX"}, {"BTC-USD.CC", "BTC-USD.CC"}, {"GSPC.INDX", "GSPC.INDX"}}
	for _, c := range cases {
		if got := idOf(c[0]); got != c[1] {
			t.Errorf("idOf(%s)=%s want %s", c[0], got, c[1])
		}
		if got := symbolOf(c[1]); got != c[0] {
			t.Errorf("symbolOf(%s)=%s want %s", c[1], got, c[0])
		}
	}
	// a suffix must never shadow the raw code of another exchange (those pass through unchanged)
	raw := []string{"US", "TO", "V", "NEO", "MX", "SA", "BA", "LSE", "IL", "XETRA", "F", "PA", "AS", "BR", "LS", "MC", "MI", "SW", "ST", "HE",
		"CO", "OL", "VI", "WAR", "TA", "JSE", "HK", "SHG", "SHE", "TSE", "KO", "KQ", "TW", "TWO", "SG", "KLSE", "BK", "JK", "NSE", "BSE", "AU", "NZ",
		"FOREX", "CC", "INDX", "MONEY", "GBOND", "COMM", "EUFUND", "NYSE", "NASDAQ"}
	for _, ex := range exchanges {
		for _, code := range raw {
			if code != ex.code && code == ex.Suffix && byCode[code] != nil {
				t.Errorf("suffix %s of %s shadows exchange code %s", ex.Suffix, ex.code, code)
			}
		}
	}
	if locOf("0700.HK").String() != "Asia/Hong_Kong" || locOf("600519.SH").String() != "Asia/Shanghai" || locOf("EURUSD.FOREX") != time.UTC {
		t.Fatal("zones")
	}
}

func TestSignAndErrors(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/real-time/AAPL.US": testdata(t, "realtime_single.json"),
		"/real-time/E401.US": [2]interface{}{401, "Unauthorized"},
		"/real-time/E402.US": [2]interface{}{402, "API Rate Limit Exceeded. Please, contact our support team."},
		"/real-time/E403.US": [2]interface{}{403, "Forbidden"},
		"/real-time/E404.US": [2]interface{}{404, "Not Found"},
		"/intraday/AAPL.US":  [2]interface{}{422, `{"errors":{"interval":["The selected interval is invalid."]}}`},
	}, nil)
	if _, err := exg.FetchTicker("AAPL.US", nil); err != nil {
		t.Fatal(err)
	}
	r := lastReq(reqs)
	if r.Header.Get("Authorization") != "Bearer tok" || r.Query.Get("api_token") != "" || r.Query.Get("fmt") != "json" {
		t.Fatalf("auth: %v %v", r.Header, r.Query)
	}
	for sym, code := range map[string]int{"E401.US": errs.CodeAccKeyError, "E402.US": errs.CodeForbidden, "E403.US": errs.CodeForbidden, "E404.US": errs.CodeDataNotFound} {
		if _, err := exg.FetchTicker(sym, nil); err == nil || err.Code != code {
			t.Errorf("%s: want %d got %v", sym, code, err)
		}
	}
	if _, err := exg.FetchOHLCV("AAPL.US", "5m", 1, 10, nil); err == nil || err.Code != errs.CodeParamInvalid || !strings.Contains(err.Error(), "interval") {
		t.Errorf("422: %v", err)
	}
	if _, err := exg.FetchOHLCV("AAPL.US", "10m", 0, 10, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Errorf("timeframe: %v", err)
	}
	if _, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 10, map[string]interface{}{banexg.ParamAdjust: "x"}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Errorf("adjust: %v", err)
	}
	noKey, err := New(map[string]interface{}{banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noKey.FetchTicker("AAPL.US", nil); err == nil {
		t.Error("a missing token must fail")
	}
}

func TestDailyBarsAndAdjust(t *testing.T) {
	exg, reqs := stubServer(t, stub{"/eod/AAPL.US": testdata(t, "eod_aapl_split.json")}, nil)
	since, until := ny("2020-08-26"), ny("2020-09-02")
	p := func(adj string) map[string]interface{} {
		return map[string]interface{}{banexg.ParamAdjust: adj, banexg.ParamUntil: until}
	}
	raw, err := exg.FetchOHLCV("AAPL.US", "1d", since, 0, p(banexg.AdjNone))
	if err != nil || len(raw) != 6 || raw[0].Time != since || raw[5].Time != until {
		t.Fatalf("raw: %v %d", err, len(raw))
	}
	q := lastReq(reqs).Query
	if q.Get("from") != "2020-08-26" || q.Get("to") != "2020-09-02" || q.Get("period") != "d" || q.Get("order") != "a" {
		t.Fatalf("query: %v", q)
	}
	if raw[0].Close != 506.09 || raw[3].Open != 127.58 || raw[0].Volume != 155552384 && raw[0].Volume <= 0 {
		t.Fatalf("raw values: %+v %+v", raw[0], raw[3])
	}
	pre, _ := exg.FetchOHLCV("AAPL.US", "1d", since, 0, p(banexg.AdjPre))
	post, _ := exg.FetchOHLCV("AAPL.US", "1d", since, 0, p(banexg.AdjPost))
	if pre[5].Close != raw[5].Close || post[0].Close != raw[0].Close {
		t.Fatalf("references: pre %v post %v", pre[5].Close, post[0].Close)
	}
	// the 4:1 split falls between bars 2 and 3: pre-split bars shrink by ~4, post-split bars grow by ~4
	if r := pre[0].Close / raw[0].Close; math.Abs(r-0.2421/0.9684) > 1e-3 {
		t.Fatalf("pre ratio %v", r)
	}
	if r := post[5].Close / raw[5].Close; math.Abs(r-0.9684/0.2421) > 1e-2 {
		t.Fatalf("post ratio %v", r)
	}
	if math.Abs(pre[3].Open-raw[3].Open*pre[3].Close/raw[3].Close) > 1e-9 {
		t.Fatal("open/close must scale alike")
	}
}

func TestLatestBarsWidenRange(t *testing.T) {
	calls := 0
	exg, reqs := stubServer(t, stub{"/eod/AAPL.US": func(q url.Values) string {
		calls++
		if calls == 1 {
			return `[{"date":"2024-01-05","open":1,"high":2,"low":1,"close":2,"adjusted_close":2,"volume":5}]`
		}
		return testdata(t, "eod_aapl_split.json")
	}}, nil)
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 3, nil)
	if err != nil || len(ks) != 3 || ks[2].Time != ny("2020-09-02") || ks[0].Time != ny("2020-08-31") || len(*reqs) != 2 {
		t.Fatalf("latest: %v %d reqs %d", err, len(ks), len(*reqs))
	}
	f1, f2 := (*reqs)[0].Query.Get("from"), (*reqs)[1].Query.Get("from")
	if f1 <= f2 || (*reqs)[0].Query.Get("to") != "" {
		t.Fatalf("range must widen backwards: %s %s", f1, f2)
	}
}

// EODHD builds weekly and monthly bars only from the days inside from..to, so from starts at the period start.
func TestWeeklyAlignsRange(t *testing.T) {
	exg, reqs := stubServer(t, stub{"/eod/AAPL.US": testdata(t, "eod_aapl_weekly.json")}, nil)
	since := ny("2024-01-10") // Wednesday
	ks, err := exg.FetchOHLCV("AAPL.US", "1w", since, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs).Query; q.Get("from") != "2024-01-08" || q.Get("period") != "w" {
		t.Fatalf("query: %v", q)
	}
	// the week of 2024-01-08 starts before since and is dropped; stamps are Mondays even when Monday was a holiday
	if len(ks) != 3 || ks[0].Time != ny("2024-01-15") || ks[2].Time != ny("2024-01-29") {
		t.Fatalf("weekly: %d %+v", len(ks), ks)
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "1M", ny("2024-01-20"), 0, nil); err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs).Query; q.Get("from") != "2024-01-01" || q.Get("period") != "m" {
		t.Fatalf("monthly query: %v", q)
	}
}

func TestIntradayWindows(t *testing.T) {
	data := testdata(t, "intraday_5m.json")
	exg, reqs := stubServer(t, stub{"/intraday/AAPL.US": func(q url.Values) string {
		if q.Get("interval") == "1m" {
			return "[]"
		}
		return data
	}}, nil)
	ks, err := exg.FetchOHLCV("AAPL.US", "5m", 1735569000*1000, 3, nil)
	if err != nil || len(ks) != 3 || ks[0].Time != 1735569000000 || ks[1].Time-ks[0].Time != 300000 {
		t.Fatalf("5m: %v %+v", err, ks)
	}
	if ks[0].Open != 252.720001 || ks[0].Volume != 2260671 {
		t.Fatalf("values: %+v", ks[0])
	}
	if q := lastReq(reqs).Query; q.Get("interval") != "5m" || q.Get("from") != "1735569000" {
		t.Fatalf("query: %v", q)
	}
	// since far in the past: 600 day windows, inclusive ends without overlap, stop once limit is reached
	*reqs = nil
	from := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 1500)
	if _, err = exg.FetchOHLCV("AAPL.US", "5m", from.UnixMilli(), 0, map[string]interface{}{banexg.ParamUntil: to.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 3 {
		t.Fatalf("windows: %d", len(*reqs))
	}
	for i, r := range *reqs {
		f, e := r.Query.Get("from"), r.Query.Get("to")
		if i > 0 {
			prev := (*reqs)[i-1].Query.Get("to")
			if f == prev {
				t.Fatalf("windows overlap: %s", f)
			}
		}
		if f >= e {
			t.Fatalf("empty window %s %s", f, e)
		}
	}
	// latest bars of a quiet symbol give up after a few empty windows
	*reqs = nil
	if ks, err = exg.FetchOHLCV("AAPL.US", "1m", 0, 10, nil); err != nil || len(ks) != 0 || len(*reqs) != maxEmptyWins {
		t.Fatalf("empty: %v %d %d", err, len(ks), len(*reqs))
	}
}

func TestTickers(t *testing.T) {
	exg, reqs := stubServer(t, stub{"/real-time/AAPL.US": func(q url.Values) string {
		if q.Get("s") != "" {
			return testdata(t, "realtime_multi.json")
		}
		return testdata(t, "realtime_single.json")
	}}, nil)
	one, err := exg.FetchTicker("AAPL.US", nil)
	if err != nil || one.Symbol != "AAPL.US" || one.Close != 349.46 || one.Last != 349.46 || one.TimeStamp != 1796677200000 || one.PreviousClose != 349.46 {
		t.Fatalf("single: %v %+v", err, one)
	}
	ts, err := exg.FetchTickers([]string{"AAPL.US", "TSLA.US", "VTI.US"}, nil)
	if err != nil || len(ts) != 3 || ts[1].Symbol != "TSLA.US" || ts[1].Change != -42.53 || ts[1].Percentage != -10.3568 || ts[2].BaseVolume != 3612282 {
		t.Fatalf("multi: %v %+v", err, ts)
	}
	if q := lastReq(reqs).Query; q.Get("s") != "TSLA.US,VTI.US" {
		t.Fatalf("s: %v", q)
	}
	if _, err = exg.FetchTickers(nil, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("no symbols: %v", err)
	}
	exg2, _ := stubServer(t, stub{"/real-time/ILL.US": `{"code":"ILL.US","timestamp":"NA","open":"NA","high":"NA","low":"NA","close":12.5,"volume":"NA","previousClose":12.0,"change":0.5,"change_p":4.1667}`}, nil)
	ill, err := exg2.FetchTicker("ILL.US", nil)
	if err != nil || ill.Close != 12.5 || ill.Open != 0 || ill.TimeStamp != 0 {
		t.Fatalf("NA: %v %+v", err, ill)
	}
	pm, err := banexgtest.PriceMap(exg, "AAPL.US", nil)
	if err != nil || pm["AAPL.US"] != 349.46 {
		t.Fatalf("price: %v %v", err, pm)
	}
}

func TestCorpActionsAndFactors(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/splits/AAPL.US": `[{"date":"2020-08-31","split":"4.000000\/1.000000"},{"date":"2021-01-04","split":"1.000000\/1.000000"},{"date":"2022-01-03","split":"1.000000\/10.000000"}]`,
		"/div/AAPL.US":    testdata(t, "div_aapl_2020.json"),
		"/eod/AAPL.US":    func(url.Values) string { return testdata(t, "eod_aapl_split.json") },
	}, nil)
	acts, err := exg.FetchCorpActions("AAPL.US", ny("2020-01-01"), ny("2022-12-31"), nil)
	if err != nil || len(acts) != 6 {
		t.Fatalf("actions: %v %d", err, len(acts))
	}
	if q := lastReq(reqs).Query; q.Get("from") != "2020-01-01" || q.Get("to") != "2022-12-31" {
		t.Fatalf("range: %v", q)
	}
	for i := 1; i < len(acts); i++ {
		if acts[i].ExTime < acts[i-1].ExTime {
			t.Fatal("not ascending")
		}
	}
	d := acts[0]
	if d.Type != banexg.CorpDividend || d.ExTime != ny("2020-02-07") || d.PayTime != ny("2020-02-13") || d.Cash != 0.77 || d.Currency != "USD" {
		t.Fatalf("dividend must use the unadjusted amount: %+v", d)
	}
	if s := acts[3]; s.Type != banexg.CorpSplit || s.Ratio != 4 || s.ExTime != ny("2020-08-31") {
		t.Fatalf("split: %+v", s)
	}
	if s := acts[5]; s.Ratio != 0.1 { // reverse split 1:10; the 1:1 entry is dropped
		t.Fatalf("reverse split: %+v", s)
	}
	fs, err := exg.FetchAdjFactors("AAPL.US", ny("2020-08-01"), ny("2020-12-31"), nil)
	if err != nil || len(fs) != 1 || fs[0].Time != ny("2020-08-31") {
		t.Fatalf("factors: %v %+v", err, fs)
	}
	// factor = (adjusted/close at the ex bar) / (adjusted/close at the first bar) = 0.9684 / 0.2421
	if math.Abs(fs[0].Factor-4.0) > 0.02 {
		t.Fatalf("factor: %v", fs[0].Factor)
	}
}

func TestIntradayAdjustUsesFactors(t *testing.T) {
	exg, _ := stubServer(t, stub{
		"/intraday/AAPL.US": `[{"timestamp":1598616000,"open":100,"high":100,"low":100,"close":100,"volume":1},{"timestamp":1598880000,"open":100,"high":100,"low":100,"close":100,"volume":1}]`,
		"/splits/AAPL.US":   `[{"date":"2020-08-31","split":"4.0/1.0"}]`,
		"/div/AAPL.US":      "[]",
		"/eod/AAPL.US":      testdata(t, "eod_aapl_split.json"),
	}, nil)
	post, err := exg.FetchOHLCV("AAPL.US", "1h", 1598616000000, 0, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPost, banexg.ParamUntil: int64(1598900000000)})
	if err != nil || len(post) != 2 || post[0].Close != 100 || math.Abs(post[1].Close-400) > 2 {
		t.Fatalf("post: %v %+v", err, post)
	}
	pre, _ := exg.FetchOHLCV("AAPL.US", "1h", 1598616000000, 0, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre, banexg.ParamUntil: int64(1598900000000)})
	if pre[1].Close != 100 || math.Abs(pre[0].Close-25) > 0.2 {
		t.Fatalf("pre: %+v", pre)
	}
}

func TestFinReports(t *testing.T) {
	exg, reqs := stubServer(t, stub{"/fundamentals/AAPL.US": func(q url.Values) string {
		switch {
		case strings.HasPrefix(q.Get("filter"), "Financials::"):
			return testdata(t, "fund_income.json")
		case strings.Contains(q.Get("filter"), "Valuation"):
			return testdata(t, "fund_valuation.json")
		}
		return testdata(t, "fund_na.json")
	}, "/fundamentals/SPY.US": testdata(t, "fund_na.json")}, nil)
	reps, err := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "quarter", 0, 2, nil)
	if err != nil || len(reps) != 2 {
		t.Fatalf("income: %v %d", err, len(reps))
	}
	if f := lastReq(reqs).Query.Get("filter"); f != "Financials::Income_Statement::quarterly" {
		t.Fatalf("filter: %s", f)
	}
	r := reps[1]
	if r.EndTime != ny("2026-09-30") || r.PubTime != ny("2026-11-03") || r.Currency != "USD" || r.Items[banexg.FinRevenue] <= 1e10 || r.Items[banexg.FinNetIncome] == 0 || r.Items[banexg.FinGrossProfit] == 0 || r.Items["totalrevenue"] != 0 || r.Period != "quarter" ||
		reps[0].EndTime >= r.EndTime || r.Symbol != "AAPL.US" {
		t.Fatalf("report: %+v", r)
	}
	if _, ok := r.Items["date"]; ok {
		t.Fatal("dates are not items")
	}
	from, _ := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "annual", ny("2026-06-01"), 5, nil)
	if len(from) != 2 || from[0].EndTime != ny("2026-06-30") {
		t.Fatalf("since: %+v", from)
	}
	val, err := exg.FetchFinReports("AAPL.US", banexg.FinValuation, "", 0, 0, nil)
	if err != nil || len(val) != 1 || val[0].Currency != "USD" || val[0].Items[banexg.FinPETTM] <= 0 || val[0].Items["pe"+"ratio"] <= 0 ||
		val[0].Items[banexg.FinDividendYield] != 0.0031 || val[0].Items[banexg.FinMarketCap] != 5078416097280 || val[0].Items[banexg.FinPB] != 45.2561 {
		t.Fatalf("valuation: %v %+v", err, val)
	}
	if none, err := exg.FetchFinReports("SPY.US", banexg.FinBalance, "annual", 0, 3, nil); err != nil || len(none) != 0 {
		t.Fatalf("NA: %v %v", err, none)
	}
	if _, err = exg.FetchFinReports("AAPL.US", banexg.FinIncome, "monthly", 0, 3, nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("monthly: %v", err)
	}
}

func TestMarketsAndCalendar(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/exchange-symbol-list/US": func(q url.Values) string {
			if q.Get("delisted") == "1" {
				return testdata(t, "symbols_us_delisted.json")
			}
			return testdata(t, "symbols_us.json")
		},
		"/v2/exchange-details/US":  testdata(t, "exchange_details_us.json"),
		"/exchange-symbol-list/HK": testdata(t, "symbols_hk.json"),
		"/v2/exchange-details/HK":  testdata(t, "exchange_details_hk.json"),
	}, map[string]interface{}{banexg.OptExchanges: []string{"US", "HK"}, OptDelisted: true})
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mars) != 5 {
		t.Fatalf("markets: %d", len(mars))
	}
	a := mars["AAPL.US"]
	if a == nil || a.ID != "AAPL.US" || a.ExgReal != "XNAS" || a.Asset != banexg.AssetStock || a.Quote != "USD" || a.Settle != "USD" || !a.Active ||
		a.TimeZone != "America/New_York" || len(a.Sessions) != 3 || a.Sessions[0].Kind != banexg.SessionPre || a.Sessions[0].Start != 240 || a.Sessions[0].End != 570 ||
		a.Sessions[1].Kind != banexg.SessionRegular || a.Sessions[1].Start != 570 || a.Sessions[1].End != 960 ||
		a.Sessions[2].Kind != banexg.SessionPost || a.Sessions[2].Start != 960 || a.Sessions[2].End != 1200 ||
		a.Stock == nil || a.Stock.ISIN != "US0378331005" {
		t.Fatalf("AAPL: %+v", a)
	}
	if s := mars["SPY.US"]; s == nil || s.Asset != banexg.AssetETF || s.ExgReal != "ARCX" {
		t.Fatalf("SPY: %+v", s)
	}
	if l := mars["LEH.US"]; l == nil || l.Active {
		t.Fatalf("delisted: %+v", l)
	}
	h := mars["0700.HK"]
	if h == nil || h.ExgReal != "XHKG" || h.Quote != "HKD" || len(h.Sessions) != 2 || h.Sessions[0].End != 12*60 || h.Sessions[1].Start != 13*60 || h.Precision.Amount != 1 {
		t.Fatalf("0700.HK: %+v", h)
	}
	if mars["2800.HK"].Stock == nil || mars["2800.HK"].Stock.ISIN != "HK2800008867" || mars["LEH.US"].Stock.ISIN != "" {
		t.Fatalf("ISIN: %+v %+v", mars["2800.HK"].Stock, mars["LEH.US"].Stock)
	}
	if mars["2800.HK"].Asset != banexg.AssetETF || mars["9999W.HK"] != nil {
		t.Fatal("asset types")
	}
	if m, err := exg.GetMarket("0700.HK"); err != nil || m.ID != "0700.HK" {
		t.Fatalf("GetMarket: %v", err)
	}
	*reqs = nil
	hk := locOf("0700.HK")
	start, end := banexg.DateMS("2026-12-23", hk), banexg.DateMS("2026-12-29", hk)
	days, err := exg.FetchCalendar("0700.HK", start, end, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 23rd and 24th (half day), 25th closed, 26th-27th weekend, 28th a bank holiday (open), 29th
	var dates []string
	for _, d := range days {
		dates = append(dates, d.Date)
	}
	if strings.Join(dates, " ") != "2026-12-23 2026-12-24 2026-12-28 2026-12-29" {
		t.Fatalf("days: %v", dates)
	}
	full, half := days[0], days[1]
	if full.HalfDay || len(full.Sessions) != 2 || full.Sessions[0].Kind != banexg.SessionRegular ||
		full.Sessions[0].Start != banexg.DateMS("2026-12-23", hk)+9*3600000+30*60000 || full.Sessions[1].Start != banexg.DateMS("2026-12-23", hk)+13*3600000 {
		t.Fatalf("full day: %+v", full)
	}
	if !half.HalfDay || len(half.Sessions) != 1 || half.Sessions[0].End != banexg.DateMS("2026-12-24", hk)+12*3600000 {
		t.Fatalf("half day (lunch break after the early close drops): %+v", half.Sessions)
	}
	if lastReq(reqs).Path != "/v2/exchange-details/HK" {
		t.Fatalf("calendar must resolve a symbol to its exchange: %s", lastReq(reqs).Path)
	}
	us, err := exg.FetchCalendar("XNYS", ny("2026-12-24"), ny("2026-12-24"), nil)
	if err != nil || len(us) != 1 || len(us[0].Sessions) != 2 || us[0].Sessions[0].Kind != banexg.SessionPre || us[0].Sessions[1].End != ny("2026-12-24")+13*3600000 {
		t.Fatalf("US early close (no after-hours): %v %+v", err, us)
	}
	// only the dates between the first and the last listed holiday are known
	span, err := exg.FetchCalendarSpan("0700.HK", nil)
	if err != nil || span.From != "2026-10-01" || span.To != "2027-01-01" {
		t.Fatalf("span: %v %+v", err, span)
	}
	all, err := exg.FetchCalendar("XHKG", banexg.DateMS("2025-01-01", hk), banexg.DateMS("2028-01-01", hk), nil)
	if err != nil || len(all) == 0 || all[0].Date != "2026-10-02" || all[len(all)-1].Date != "2026-12-31" {
		t.Fatalf("outside the known span nothing is listed: %v %d", err, len(all))
	}
	if err := banexg.CheckCalendar(all, hk); err != nil {
		t.Fatal(err)
	}
	if open, err := exg.FetchCalendar("HK", 0, 0, nil); err != nil || len(open) != len(all) {
		t.Fatalf("open bounds mean the known span: %v %d", err, len(open))
	}
	if past, err := exg.FetchCalendar("HK", banexg.DateMS("2025-03-03", hk), banexg.DateMS("2025-03-07", hk), nil); err != nil || len(past) != 0 {
		t.Fatalf("unknown year: %v %v", err, past)
	}
	reg, err := exg.FetchCalendar("US", ny("2026-12-23"), ny("2026-12-23"), nil)
	if err != nil || len(reg) != 1 || len(reg[0].Sessions) != 3 || reg[0].Sessions[2].Kind != banexg.SessionPost || reg[0].Sessions[2].End != ny("2026-12-23")+20*3600000 {
		t.Fatalf("US full day: %v %+v", err, reg)
	}
}

func TestMarketsWithoutDetailsPlan(t *testing.T) {
	exg, _ := stubServer(t, stub{"/exchange-symbol-list/US": testdata(t, "symbols_us.json"),
		"/v2/exchange-details/US": [2]interface{}{403, "Forbidden"}}, nil)
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil || len(mars) != 2 || len(mars["AAPL.US"].Sessions) != 0 || mars["AAPL.US"].TimeZone != "America/New_York" {
		t.Fatalf("details are optional: %v %d", err, len(mars))
	}
}

func TestExchangeCodeOf(t *testing.T) {
	exg, _ := stubServer(t, stub{}, nil)
	for in, want := range map[string]string{"AAPL.US": "US", "600519.SH": "SHG", "XHKG": "HK", "XNAS": "US", "SHE": "SHE", "SZ": "SHE", "jp": "TSE", "FOREX": "FOREX", "EURUSD.FOREX": "FOREX"} {
		if got := exg.exchangeCodeOf(in); got != want {
			t.Errorf("exchangeCodeOf(%s)=%s want %s", in, got, want)
		}
	}
	// a code EODHD does not have is an error, never another exchange's calendar
	if _, err := exg.FetchCalendar("NOPE", 0, 0, nil); err == nil {
		t.Error("unknown calendar market must fail")
	}
	if _, err := exg.FetchCalendar("", 0, 0, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Errorf("empty calendar market: %v", err)
	}
}

// Matching of JSON keys is case-insensitive in encoding/json; none of EODHD's records carries two keys that differ
// only in case, so the structs cannot cross-assign fields.
func TestNoCaseCollidingKeys(t *testing.T) {
	for _, name := range []string{"eod_aapl_split.json", "realtime_multi.json", "div_aapl_2020.json", "intraday_5m.json"} {
		var rows []map[string]interface{}
		if err := jsonUnmarshal(testdata(t, name), &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			seen := map[string]bool{}
			for k := range row {
				if seen[strings.ToLower(k)] {
					t.Fatalf("%s: keys differ only in case: %s", name, k)
				}
				seen[strings.ToLower(k)] = true
			}
		}
	}
}

func jsonUnmarshal(s string, v interface{}) error { return json.Unmarshal([]byte(s), v) }

// catalog-changing options separate the markets cache through MarketsKey; Name stays stable
func TestMarketsKeyByOptions(t *testing.T) {
	keys := map[string]bool{}
	for _, opts := range []map[string]interface{}{
		{}, {banexg.OptExchanges: []string{"US", "LSE"}}, {OptDelisted: true}, {banexg.OptExchanges: []string{"US"}, OptDelisted: true},
	} {
		exg, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		if exg.Name != "EODHD" {
			t.Fatalf("Name must stay stable, got %q", exg.Name)
		}
		keys[exg.MarketsKey] = true
	}
	if len(keys) != 4 {
		t.Fatalf("each catalog needs its own MarketsKey: %v", keys)
	}
}

func TestFinReportsTTM(t *testing.T) {
	exg, reqs := stubServer(t, stub{"/fundamentals/AAPL.US": func(q url.Values) string {
		return `{"2025-12-31":{"date":"2025-12-31","filing_date":"2026-01-30","totalRevenue":"4"},"2026-03-31":{"date":"2026-03-31","filing_date":"2026-05-01","totalRevenue":"3"},` +
			`"2026-06-30":{"date":"2026-06-30","filing_date":"2026-08-01","totalRevenue":"2"},"2026-09-30":{"date":"2026-09-30","filing_date":"2026-11-03","totalRevenue":"1"}}`
	}}, nil)
	reps, err := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "ttm", 0, 0, nil)
	if err != nil || len(reps) != 1 || reps[0].Period != "ttm" || reps[0].Items[banexg.FinRevenue] != 10 || reps[0].PubTime != ny("2026-11-03") {
		t.Fatalf("ttm: %v %+v", err, reps)
	}
	if f := lastReq(reqs).Query.Get("filter"); f != "Financials::Income_Statement::quarterly" {
		t.Fatalf("filter: %s", f)
	}
	if _, err = exg.FetchFinReports("AAPL.US", banexg.FinBalance, "ttm", 0, 0, nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("balance ttm: %v", err)
	}
}

// A split with no old share count must not become an infinite ratio.
func TestSplitWithoutOldShares(t *testing.T) {
	exg, _ := stubServer(t, stub{"/div/AAPL.US": `[]`, "/splits/AAPL.US": `[{"date":"2020-08-31","split":"4/0"},{"date":"2021-01-04","split":"4"}]`}, nil)
	res, err := exg.FetchCorpActions("AAPL.US", 0, 0, nil)
	if err != nil || len(res) != 0 {
		t.Fatalf("%v %v", err, res)
	}
}

// A regular session that runs past local midnight is cut there, each piece under its own date.
func TestCalendarCutsAtMidnight(t *testing.T) {
	exg, _ := stubServer(t, stub{"/v2/exchange-details/XX": `{"data":{"Name":"Night","Code":"XX","Timezone":"Asia/Tokyo","TradingHours":{"Open":"22:00:00","Close":"02:00:00","WorkingDays":"Mon,Tue"},` +
		`"ExchangeHolidays":{"2026-12-01":{"Holiday":"a","Type":"Bank"},"2026-12-31":{"Holiday":"b","Type":"Official"}}}}`}, nil)
	loc, _ := time.LoadLocation("Asia/Tokyo")
	days, err := exg.FetchCalendar("ABC.XX", banexg.DateMS("2026-12-07", loc), banexg.DateMS("2026-12-09", loc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := banexg.CheckCalendar(days, loc); err != nil {
		t.Fatal(err)
	}
	// Mon 22-24, Tue 00-02 and 22-24, Wed 00-02
	if len(days) != 3 || len(days[0].Sessions) != 1 || len(days[1].Sessions) != 2 || days[2].Date != "2026-12-09" ||
		days[1].Sessions[0].Start != banexg.DateMS("2026-12-08", loc) || days[1].Sessions[0].End != banexg.ClockMS("2026-12-08", loc, 120) ||
		days[0].Sessions[0].End != banexg.DateMS("2026-12-08", loc) {
		t.Fatalf("cut: %+v", days)
	}
}
