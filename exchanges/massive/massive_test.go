package massive

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var testdata = banexgtest.Fixture

type recorded = banexgtest.Req

// stub answers by path (a page reached through next_url is keyed "path?cursor"). A value is the body, {status, body},
// or func(query string) string.
type stub map[string]interface{}

func newExg(t *testing.T, opts map[string]interface{}) *Massive {
	t.Helper()
	o := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptProxy: "no", banexg.OptMinIntervalMs: int64(1)}
	for k, v := range opts {
		o[k] = v
	}
	exg, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

func stubServer(t *testing.T, routes stub) (*Massive, *[]recorded) {
	t.Helper()
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		status, out := 404, `{"status":"NOT_FOUND","message":"no stub"}`
		key := r.Path
		if q, _ := url.ParseQuery(r.Query); q.Get("cursor") != "" {
			key += "?cursor"
		}
		switch v := routes[key].(type) {
		case string:
			status, out = 200, v
		case [2]interface{}:
			status, out = v[0].(int), v[1].(string)
		case func(string) string:
			status, out = 200, v(r.Query)
		}
		return banexgtest.Reply{status, out}
	})
	exg := newExg(t, nil)
	exg.Hosts.Prod[HostRest] = srv.URL
	return exg, srv.Log()
}

func lastReq(reqs *[]recorded) recorded { return (*reqs)[len(*reqs)-1] }

func TestMarkets(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/v3/reference/tickers":        testdata(t, "tickers_p1.json"),
		"/v3/reference/tickers?cursor": testdata(t, "tickers_p2.json"),
	})
	if _, err := exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	// one query per type, each followed through next_url; the next_url host (api.polygon.io) is replaced by the configured host
	var queries []string
	for _, r := range *reqs {
		if r.Header.Get("Authorization") != "Bearer key" {
			t.Fatalf("auth header: %v", r.Header)
		}
		if strings.Contains(r.Query, "limit=1000") {
			queries = append(queries, r.Query)
		}
	}
	if len(*reqs) != 10 || len(queries) != 5 || !strings.Contains(queries[0], "type=CS") || !strings.Contains(queries[0], "market=stocks") || !strings.Contains(queries[0], "locale=us") {
		t.Fatalf("requests %d: %v", len(*reqs), queries)
	}
	a, err := exg.GetMarket("A.US")
	if err != nil || a.ID != "A" || a.Quote != "USD" || a.Settle != "USD" || a.ExgReal != "XNYS" || a.Asset != banexg.AssetStock ||
		a.Type != banexg.MarketSpot || !a.Spot || !a.Active || a.Precision.Amount != 1 {
		t.Fatalf("A: %v %+v", err, a)
	}
	if spy, err := exg.GetMarket("SPY.US"); err != nil || spy.Asset != banexg.AssetETF || spy.ExgReal != "ARCX" {
		t.Fatalf("SPY: %v %+v", err, spy)
	}
	if brk, err := exg.GetMarket("BRK.B.US"); err != nil || brk.ID != "BRK.B" {
		t.Fatalf("BRK.B: %v %+v", err, brk)
	}
}

func TestMarketsBySymbols(t *testing.T) {
	exg := newExg(t, map[string]interface{}{banexg.OptSymbols: []string{"AAPL.US"}})
	srv := banexgtest.NewStub(t, func(*banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(`{"results":[{"ticker":"AAPL","type":"CS","active":true,"primary_exchange":"XNAS"}],"status":"OK"}`)
	})
	exg.Hosts.Prod[HostRest] = srv.URL
	mars, err := exg.LoadMarkets(true, nil)
	query := srv.Last("", "").Query
	if err != nil || len(mars) != 1 || mars["AAPL.US"].ExgReal != "XNAS" || !strings.Contains(query, "ticker=AAPL") || strings.Contains(query, "type=") {
		t.Fatalf("%v %v %s", err, mars, query)
	}
}

func TestTimeframe(t *testing.T) {
	for in, want := range map[string]string{"1m": "1/minute/true", "5m": "5/minute/true", "4h": "4/hour/true", "1d": "1/day/false", "1w": "1/week/false", "1M": "1/month/false", "1y": "1/year/false"} {
		mult, span, intra, err := tfToSpan(in)
		if got := fmt.Sprintf("%d/%s/%v", mult, span, intra); err != nil || got != want {
			t.Fatalf("%s: %v %s", in, err, got)
		}
	}
	for _, bad := range []string{"0m", "m", "1x", ""} {
		if _, _, _, err := tfToSpan(bad); err == nil || err.Code != errs.CodeInvalidTimeFrame {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestTradeDaySessions(t *testing.T) {
	// an old day bar is stamped 00:00 ET; from 2026-12-07 on 9 PM ET of the evening before. Both give 00:00 ET of the trade date.
	if got := dayBarTime(1577941200000); got != 1577941200000 {
		t.Fatalf("old stamp changed: %d", got)
	}
	if got, want := dayBarTime(banexg.ClockMS("2026-12-07", banexg.NYLoc, -180)), banexg.DateMS("2026-12-07", banexg.NYLoc); got != want {
		t.Fatalf("new stamp: %d want %d", got, want)
	}
	if tradeDayStart("2026-12-04") != banexg.DateMS("2026-12-04", banexg.NYLoc) || tradeDayStart("2026-12-07") != banexg.ClockMS("2026-12-06", banexg.NYLoc, 1260) ||
		tradeDayStart("2026-12-08") != banexg.ClockMS("2026-12-07", banexg.NYLoc, 1260) {
		t.Fatal("trade day start around the cutover")
	}
}

func TestOHLCV(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/v2/aggs/ticker/AAPL/range/1/day/2020-01-02/2020-01-10":           testdata(t, "aggs_day_p1.json"),
		"/v2/aggs/ticker/AAPL/range/1/day/1578114000000/2020-01-10?cursor": testdata(t, "aggs_day_p2.json"),
	})
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", banexg.DateMS("2020-01-02", banexg.NYLoc), 0, map[string]interface{}{banexg.ParamUntil: banexg.DateMS("2020-01-10", banexg.NYLoc)})
	if err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 2 {
		t.Fatalf("pages: %v", *reqs)
	}
	for _, want := range []string{"adjusted=false", "sort=asc", "limit=50000"} {
		if q := (*reqs)[0].Query; !strings.Contains(q, want) {
			t.Fatalf("query %q lacks %s", q, want)
		}
	}
	if len(ks) != 4 || ks[0].Time != 1577941200000 || ks[0].Open != 74.06 || ks[0].Volume != 135647456 || ks[0].TradeNum != 1 ||
		math.Abs(ks[0].Quote-135647456*74.6099) > 1 || ks[3].Close != 78 || ks[3].Time <= ks[2].Time || ks[2].Time <= ks[1].Time {
		t.Fatalf("klines: %v", ks)
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "2x", 0, 1, nil); err == nil {
		t.Fatal("bad timeframe accepted")
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "1d", 0, 1, map[string]interface{}{banexg.ParamAdjust: "x"}); err == nil {
		t.Fatal("bad adjust accepted")
	}
}

// bar renders a flat daily bar of a date with the new (9 PM ET of the evening before) or the old stamp.
func bar(ts int64, c float64) string {
	return fmt.Sprintf(`{"t":%d,"o":%v,"h":%v,"l":%v,"c":%v,"v":10,"vw":%v,"n":1}`, ts, c, c, c, c, c)
}

func TestOHLCVLatest(t *testing.T) {
	desc := `{"status":"OK","results":[` + strings.Join([]string{
		bar(banexg.ClockMS("2026-12-08", banexg.NYLoc, -180), 3), bar(banexg.ClockMS("2026-12-07", banexg.NYLoc, -180), 2), bar(banexg.DateMS("2026-12-04", banexg.NYLoc), 1)}, ",") + `]}`
	exg, reqs := stubServer(t, stub{"/v2/aggs/ticker/AAPL/range/1/day/" + firstDay + "/" + banexg.DateStr(exgNow(t)+24*3600*1000, banexg.NYLoc): desc})
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs).Query; !strings.Contains(q, "sort=desc") {
		t.Fatalf("latest bars page backwards: %s", q)
	}
	// newest two bars, ascending, stamped at 00:00 ET of the trade date
	if len(ks) != 2 || ks[0].Time != banexg.DateMS("2026-12-07", banexg.NYLoc) || ks[1].Time != banexg.DateMS("2026-12-08", banexg.NYLoc) || ks[0].Close != 2 || ks[1].Close != 3 {
		t.Fatalf("latest: %v", ks)
	}
}

func exgNow(t *testing.T) int64 { return newExg(t, nil).MilliSeconds() }

func TestOHLCVAdjust(t *testing.T) {
	// raw daily bars around a 1:4 split (ex 2020-08-31) and a 1.0 dividend (ex 2020-09-02)
	dates := []string{"2020-08-28", "2020-08-31", "2020-09-01", "2020-09-02", "2020-09-03"}
	closes := []float64{400, 100, 101, 100, 102}
	var rows []string
	for i, d := range dates {
		rows = append(rows, bar(banexg.DateMS(d, banexg.NYLoc), closes[i]))
	}
	exg, reqs := stubServer(t, stub{
		"/v2/aggs/ticker/AAPL/range/1/day/2020-08-28/2020-09-03": `{"status":"OK","results":[` + strings.Join(rows, ",") + `]}`,
		"/stocks/v1/splits":    `{"status":"OK","results":[{"adjustment_type":"forward_split","execution_date":"2020-08-31","split_from":1,"split_to":4,"ticker":"AAPL"}]}`,
		"/stocks/v1/dividends": `{"status":"OK","results":[{"cash_amount":1,"currency":"USD","ex_dividend_date":"2020-09-02","pay_date":"2020-09-10","ticker":"AAPL"}]}`,
	})
	fetch := func(adj string) []*banexg.Kline {
		ks, err := exg.FetchOHLCV("AAPL.US", "1d", banexg.DateMS("2020-08-28", banexg.NYLoc), 0,
			map[string]interface{}{banexg.ParamAdjust: adj, banexg.ParamUntil: banexg.DateMS("2020-09-03", banexg.NYLoc)})
		if err != nil {
			t.Fatal(err)
		}
		return ks
	}
	// factors: split 400/(400/4) = 4 from 08-31, then dividend 101/(101-1) = 1.01 from 09-02 (cumulative 4.04)
	check := func(name string, ks []*banexg.Kline, want ...float64) {
		for i, w := range want {
			if math.Abs(ks[i].Close-w) > 1e-9 || math.Abs(ks[i].High-w) > 1e-9 || ks[i].Volume != 10 {
				t.Fatalf("%s bar %d: %v want %v", name, i, ks[i], w)
			}
		}
	}
	check("post", fetch(banexg.AdjPost), 400, 400, 404, 404, 412.08)
	check("pre", fetch(banexg.AdjPre), 400/4.04, 400/4.04, 404/4.04, 100, 102)
	check("none", fetch(banexg.AdjNone), 400, 100, 101, 100, 102)
	for _, r := range *reqs {
		if strings.Contains(r.Path, "/aggs/") && !strings.Contains(r.Query, "adjusted=false") {
			t.Fatalf("bars must be fetched raw: %s", r.Query)
		}
	}
}

func TestTickers(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/v2/snapshot/locale/us/markets/stocks/tickers/AAPL": testdata(t, "snapshot.json"),
		"/v2/snapshot/locale/us/markets/stocks/tickers":      testdata(t, "snapshots.json"),
	})
	tk, err := exg.FetchTicker("AAPL.US", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Symbol != "AAPL.US" || tk.Last != 120.47 || tk.Bid != 120.46 || tk.BidVolume != 8 || tk.Ask != 120.47 || tk.AskVolume != 4 ||
		tk.Open != 119.62 || tk.High != 120.53 || tk.Close != 120.4229 || tk.BaseVolume != 28727868 || tk.PreviousClose != 119.49 ||
		tk.Change != 0.98 || tk.Percentage != 0.82 || tk.TimeStamp != 1605195918306 {
		t.Fatalf("ticker: %+v", tk)
	}
	tks, err := exg.FetchTickers([]string{"BCAT.US", "ZZZ.US"}, nil)
	if err != nil || len(tks) != 2 {
		t.Fatalf("tickers: %v %v", err, tks)
	}
	if q := lastReq(reqs).Query; !strings.Contains(q, "tickers=BCAT%2CZZZ") {
		t.Fatalf("query: %s", q)
	}
	if tks[0].Last != 20.506 || tks[0].Change != -0.124 {
		t.Fatalf("BCAT: %+v", tks[0])
	}
	// no trade yet today: the minute bar gives the price and the change is derived from the previous close
	if z := tks[1]; z.Symbol != "ZZZ.US" || z.Last != 55.5 || z.PreviousClose != 55 || z.Open != 0 || math.Abs(z.Change-0.5) > 1e-9 {
		t.Fatalf("ZZZ: %+v", z)
	}
	if prices, err := banexgtest.PriceMap(exg, "BCAT.US", nil); err != nil || prices["BCAT.US"] != 20.506 {
		t.Fatalf("prices: %v %v", err, prices)
	}
}

func TestOrderBook(t *testing.T) {
	exg, _ := stubServer(t, stub{"/v2/last/nbbo/AAPL": testdata(t, "last_quote.json")})
	bk, err := exg.FetchOrderBook("AAPL.US", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bk.Symbol != "AAPL.US" || bk.Bids.Price[0] != 127.96 || bk.Bids.Size[0] != 1 || bk.Asks.Price[0] != 127.98 || bk.Asks.Size[0] != 7 ||
		bk.TimeStamp != 1617827221349 || bk.Limit != 1 {
		t.Fatalf("book: %+v", bk)
	}
}

func TestCalendar(t *testing.T) {
	exg, _ := stubServer(t, stub{"/v1/marketstatus/upcoming": testdata(t, "holidays.json"),
		"/v3/reference/tickers": testdata(t, "tickers_p1.json"), "/v3/reference/tickers?cursor": testdata(t, "tickers_p2.json")})
	at := func(date string) int64 { return banexg.ClockMS(date, banexg.NYLoc, 600) }
	exg.clock = func() int64 { return at("2020-11-24") }
	days, err := exg.FetchCalendar("XNYS", banexg.DateMS("2020-11-20", banexg.NYLoc), banexg.DateMS("2020-12-01", banexg.NYLoc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
	var dates []string
	for _, d := range days {
		dates = append(dates, d.Date)
	}
	// known from today (11-24) to the last listed holiday (11-27): 11-26 is closed; 11-20/23 are past and 11-30 on
	// is beyond the published horizon, neither is answered as a plain weekday
	if strings.Join(dates, ",") != "2020-11-24,2020-11-25,2020-11-27" {
		t.Fatalf("dates: %v", dates)
	}
	if span, err := exg.FetchCalendarSpan("XNYS", nil); err != nil || span.From != "2020-11-24" || span.To != "2020-11-27" {
		t.Fatalf("span: %v %+v", err, span)
	}
	if span, err := exg.FetchCalendarSpan("OTCM", nil); err != nil || span.To != "2020-11-26" {
		t.Fatalf("otc span ends at its own last holiday: %v %+v", err, span)
	}
	full, half := days[1], days[2]
	if full.HalfDay || len(full.Sessions) != 3 || full.Sessions[1].Kind != banexg.SessionRegular ||
		full.Sessions[1].Start != banexg.ClockMS("2020-11-25", banexg.NYLoc, 570) || full.Sessions[1].End != banexg.ClockMS("2020-11-25", banexg.NYLoc, 960) ||
		full.Sessions[0].Kind != banexg.SessionPre || full.Sessions[0].Start != banexg.ClockMS("2020-11-25", banexg.NYLoc, 240) ||
		full.Sessions[2].Kind != banexg.SessionPost || full.Sessions[2].End != banexg.ClockMS("2020-11-25", banexg.NYLoc, 1200) {
		t.Fatalf("full day: %+v", full)
	}
	if !half.HalfDay || half.Sessions[1].End != banexg.ClockMS("2020-11-27", banexg.NYLoc, 780) || half.Sessions[1].Start != banexg.ClockMS("2020-11-27", banexg.NYLoc, 570) ||
		half.Sessions[2].Start != half.Sessions[1].End || half.Sessions[2].End != banexg.ClockMS("2020-11-27", banexg.NYLoc, 1020) {
		t.Fatalf("half day: %+v", half)
	}
	// open bounds: today to the horizon
	if def, err := exg.FetchCalendar("", 0, 0, nil); err != nil || len(def) != 3 {
		t.Fatalf("default range: %v %d", err, len(def))
	}
	// once every listed holiday is in the past nothing is known
	exg.clock = func() int64 { return at("2026-12-01") }
	if none, err := exg.FetchCalendar("XNYS", 0, 0, nil); err != nil || len(none) != 0 {
		t.Fatalf("nothing known: %v %v", err, none)
	}
	if span, err := exg.FetchCalendarSpan("XNYS", nil); err != nil || span.From != "" || span.To != "" {
		t.Fatalf("empty span: %v %+v", err, span)
	}
	// NASDAQ and OTC use their own holiday lists; an unknown market is an error, not the NYSE calendar
	exg.clock = func() int64 { return at("2020-11-24") }
	if nd, err := exg.FetchCalendar("XNAS", banexg.DateMS("2020-11-26", banexg.NYLoc), banexg.DateMS("2020-11-26", banexg.NYLoc), nil); err != nil || len(nd) != 0 {
		t.Fatalf("nasdaq thanksgiving: %v %v", err, nd)
	}
	if _, err := exg.FetchCalendar("XLON", 0, 0, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("unknown market: %v", err)
	}
	if _, err := exg.FetchCalendar("NOPE.US", 0, 0, nil); err == nil {
		t.Fatal("an unknown symbol must fail")
	}
	if sym, err := exg.FetchCalendar("SPY.US", 0, 0, nil); err != nil || len(sym) != 3 {
		t.Fatalf("symbol resolves to its exchange list: %v %d", err, len(sym))
	}
}

// A trade date of the 24/5 calendar starts with the overnight session of the evening before (Sunday for Monday); the
// evening of a closed holiday is not listed.
func TestCalendarOvernight(t *testing.T) {
	exg, _ := stubServer(t, stub{"/v1/marketstatus/upcoming": `[{"date":"2026-12-25","exchange":"NYSE","name":"Christmas","status":"closed"},
		{"date":"2027-01-01","exchange":"NYSE","name":"New Year","status":"closed"}]`})
	exg.clock = func() int64 { return banexg.ClockMS("2026-12-11", banexg.NYLoc, 600) }
	days, err := exg.FetchCalendar("XNYS", banexg.DateMS("2026-12-11", banexg.NYLoc), banexg.DateMS("2026-12-28", banexg.NYLoc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
	by := map[string]*banexg.TradingDay{}
	for _, d := range days {
		by[d.Date] = d
	}
	mon := by["2026-12-14"]
	if len(days) != 11 || mon == nil || len(mon.Sessions) != 4 || mon.Sessions[0].Kind != banexg.SessionNight ||
		mon.Sessions[0].Start != banexg.ClockMS("2026-12-13", banexg.NYLoc, 1260) || mon.Sessions[0].End != mon.Sessions[1].Start {
		t.Fatalf("monday: %d %+v", len(days), mon)
	}
	if fri := by["2026-12-11"]; len(fri.Sessions) != 4 || fri.Sessions[0].Kind != banexg.SessionNight {
		t.Fatalf("friday: %+v", fri)
	}
	if after := by["2026-12-28"]; len(after.Sessions) != 4 { // Sunday evening after the Friday holiday
		t.Fatalf("monday after christmas: %+v", after)
	}
	if by["2026-12-25"] != nil || len(by["2026-12-24"].Sessions) != 4 {
		t.Fatalf("christmas: %+v", by["2026-12-24"])
	}
	// the evening of a closed weekday holiday: the overnight session of the next trade date is not listed
	exg2, _ := stubServer(t, stub{"/v1/marketstatus/upcoming": `[{"date":"2027-11-25","exchange":"NYSE","name":"Thanksgiving","status":"closed"},
		{"date":"2027-11-26","exchange":"NYSE","name":"Thanksgiving","status":"early-close","open":"2027-11-26T14:30:00.000Z","close":"2027-11-26T18:00:00.000Z"}]`})
	exg2.clock = func() int64 { return banexg.ClockMS("2027-11-23", banexg.NYLoc, 600) }
	days, err = exg2.FetchCalendar("XNYS", 0, 0, nil)
	if err != nil || len(days) != 3 || days[2].Date != "2027-11-26" || len(days[1].Sessions) != 4 {
		t.Fatalf("known up to the last holiday only: %v %+v", err, days)
	}
	if fri := days[2]; len(fri.Sessions) != 3 || fri.Sessions[0].Kind != banexg.SessionPre || !fri.HalfDay {
		t.Fatalf("no overnight session after a closed holiday: %+v", fri)
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
}

func TestCorpActions(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/stocks/v1/splits":    testdata(t, "splits.json"),
		"/stocks/v1/dividends": testdata(t, "dividends.json"),
	})
	acts, err := exg.FetchCorpActions("AAPL.US", banexg.DateMS("2020-01-01", banexg.NYLoc), banexg.DateMS("2025-12-31", banexg.NYLoc), nil)
	if err != nil {
		t.Fatal(err)
	}
	q := (*reqs)[0].Query
	if !strings.Contains(q, "execution_date.gte=2020-01-01") || !strings.Contains(q, "execution_date.lte=2025-12-31") || !strings.Contains(q, "ticker=AAPL") || !strings.Contains(q, "sort=execution_date.asc") {
		t.Fatalf("split query: %s", q)
	}
	if len(acts) != 3 {
		t.Fatalf("actions: %+v", acts)
	}
	fwd, rev, div := acts[0], acts[1], acts[2]
	if fwd.Type != banexg.CorpSplit || fwd.Ratio != 4 || fwd.ExTime != banexg.DateMS("2020-08-31", banexg.NYLoc) || fwd.Symbol != "AAPL.US" ||
		rev.Ratio != 0.1 || rev.ExTime != banexg.DateMS("2021-03-01", banexg.NYLoc) ||
		div.Type != banexg.CorpDividend || div.Cash != 0.26 || div.Currency != "USD" || div.ExTime != banexg.DateMS("2025-08-11", banexg.NYLoc) || div.PayTime != banexg.DateMS("2025-08-14", banexg.NYLoc) {
		t.Fatalf("actions: %+v %+v %+v", fwd, rev, div)
	}
}

func TestFinReports(t *testing.T) {
	exg, reqs := stubServer(t, stub{
		"/stocks/financials/v1/income-statements": testdata(t, "income.json"),
		"/stocks/financials/v1/ratios":            testdata(t, "ratios.json"),
	})
	rs, err := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "quarter", banexg.DateMS("2025-01-01", banexg.NYLoc), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := lastReq(reqs).Query
	if !strings.Contains(q, "tickers=AAPL") || !strings.Contains(q, "timeframe=quarterly") || !strings.Contains(q, "period_end.gte=2025-01-01") || !strings.Contains(q, "sort=period_end.asc") {
		t.Fatalf("query: %s", q)
	}
	r := rs[1]
	if len(rs) != 2 || r.Symbol != "AAPL.US" || r.Statement != banexg.FinIncome || r.Period != "quarter" || r.EndTime != banexg.DateMS("2025-09-27", banexg.NYLoc) ||
		r.PubTime != banexg.DateMS("2025-10-31", banexg.NYLoc) || r.Items["revenue"] != 102466000000 || r.Items[banexg.FinEPSBasic] != 1.58 ||
		r.Items[banexg.FinNetIncome] != 27466000000 || len(r.Items) != 3 {
		t.Fatalf("report: %+v", r)
	}
	if _, ok := r.Items["fiscal_year"]; ok {
		t.Fatal("fiscal year is not an item")
	}
	// newest first from the source, ascending in the result
	if _, err = exg.FetchFinReports("AAPL.US", banexg.FinIncome, "annual", 0, 2, nil); err != nil || !strings.Contains(lastReq(reqs).Query, "sort=period_end.desc") {
		t.Fatalf("latest: %v %s", err, lastReq(reqs).Query)
	}
	val, err := exg.FetchFinReports("AAPL.US", banexg.FinValuation, "", 0, 0, nil)
	if err != nil || len(val) != 1 || val[0].Items[banexg.FinPETTM] != 34.84 || val[0].Items[banexg.FinPB] != 52.16 ||
		val[0].Items[banexg.FinDividendYield] != 0.0044 || val[0].Items["cash_ratio"] != 0.19 || val[0].Items[banexg.FinCash] != 0 || val[0].Items[banexg.FinROE] != 1.5284 || val[0].EndTime != banexg.DateMS("2024-09-19", banexg.NYLoc) ||
		!strings.Contains(lastReq(reqs).Query, "ticker=AAPL") {
		t.Fatalf("ratios: %v %+v", err, val)
	}
	if _, err = exg.FetchFinReports("AAPL.US", banexg.FinBalance, "ttm", 0, 0, nil); err == nil {
		t.Fatal("balance sheets have no ttm")
	}
	if _, err = exg.FetchFinReports("AAPL.US", "x", "annual", 0, 0, nil); err == nil {
		t.Fatal("unknown statement accepted")
	}
}

func TestErrorMapping(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		code   int
	}{
		{401, `{"status":"ERROR","request_id":"x","error":"Unknown API Key"}`, errs.CodeAccKeyError},
		{403, `{"status":"NOT_AUTHORIZED","request_id":"x","message":"You are not entitled to this data. Please upgrade your plan."}`, errs.CodeForbidden},
		{404, `{"status":"NOT_FOUND","request_id":"x","message":"Ticker not found."}`, errs.CodeDataNotFound},
		{429, `{"status":"ERROR","request_id":"x","error":"You've exceeded the maximum requests per minute."}`, errs.CodeRateLimit},
		{400, `{"status":"ERROR","request_id":"x","error":"bad parameter"}`, errs.CodeParamInvalid},
	} {
		err := mapApiError(nil, c.status, c.body)
		if err == nil || err.Code != c.code {
			t.Fatalf("%d: %v", c.status, err)
		}
	}
	if err := mapApiError(nil, 502, "<html>"); err != nil {
		t.Fatalf("gateway error: %v", err)
	}
	exg, _ := stubServer(t, stub{"/v2/last/nbbo/AAPL": [2]interface{}{403, `{"status":"NOT_AUTHORIZED","message":"upgrade"}`}})
	if _, err := exg.FetchOrderBook("AAPL.US", 1, nil); err == nil || err.Code != errs.CodeForbidden {
		t.Fatalf("book: %v", err)
	}
}

func TestMissingKey(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchTicker("AAPL.US", nil); err == nil {
		t.Fatal("a call without key must fail before the request")
	}
}

func TestWsMessages(t *testing.T) {
	exg := newExg(t, nil)
	client := &banexg.WsClient{URL: "wss://socket.massive.com/stocks", AccName: "default"}
	trades := banexg.GetWsOutChan(exg.Exchange, client.Prefix("trades"), func(n int) chan *banexg.Trade { return make(chan *banexg.Trade, n) }, nil)
	books := banexg.GetWsOutChan(exg.Exchange, client.Prefix("book"), func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, nil)
	candles := banexg.GetWsOutChan(exg.Exchange, client.Prefix("candle"), func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, nil)
	if err := exg.handleStream(client, testdata(t, "ws_events.json")); err != nil {
		t.Fatal(err)
	}
	if tr := <-trades; tr.Symbol != "MSFT.US" || tr.ID != "12345" || tr.Price != 114.125 || tr.Amount != 100 || tr.Cost != 11412.5 || tr.Timestamp != 1536036818784 {
		t.Fatalf("trade: %+v", tr)
	}
	if bk := <-books; bk.Symbol != "MSFT.US" || bk.Bids.Price[0] != 114.125 || bk.Bids.Size[0] != 100 || bk.Asks.Price[0] != 114.128 || bk.Asks.Size[0] != 160 || bk.TimeStamp != 1536036818784 {
		t.Fatalf("book: %+v", bk)
	}
	if c := <-candles; c.Symbol != "GTE.US" || c.TimeFrame != "1m" || c.Time != 1610144640000 || c.Open != 0.4488 || c.Close != 0.4486 || c.Volume != 4110 || c.High != 0.4489 {
		t.Fatalf("candle: %+v", c)
	}
	// a one-sided quote omits the bid fields
	if err := exg.handleStream(client, `[{"ev":"Q","sym":"X","ap":10,"as":5,"t":1}]`); err != nil {
		t.Fatal(err)
	}
	if bk := <-books; len(bk.Bids.Price) != 0 || bk.Asks.Price[0] != 10 {
		t.Fatalf("one sided book: %+v", bk)
	}
	if err := exg.handleStream(client, `[{"ev":"status","status":"auth_failed","message":"bad key"}]`); err != nil {
		t.Fatal(err)
	}
}

func TestSubMsgAndURL(t *testing.T) {
	b, _ := json.Marshal(subMsg("subscribe", channelKeys(WsChanTrades, []string{"AAPL.US", "MSFT.US"})))
	if string(b) != `{"action":"subscribe","params":"T.AAPL,T.MSFT"}` {
		t.Fatalf("subscribe: %s", b)
	}
	b, _ = json.Marshal(subMsg("unsubscribe", []string{banexg.WsKey(WsChanMinute, "AAPL"), banexg.WsKey(WsChanQuotes, "AAPL")}))
	if string(b) != `{"action":"unsubscribe","params":"AM.AAPL,Q.AAPL"}` {
		t.Fatalf("unsubscribe: %s", b)
	}
	exg := newExg(t, nil)
	if u, err := exg.dataURL(map[string]interface{}{}); err != nil || u != "wss://socket.massive.com/stocks" {
		t.Fatalf("realtime: %v %v", u, err)
	}
	if u, err := exg.dataURL(map[string]interface{}{banexg.ParamFeed: FeedDelayed}); err != nil || u != "wss://delayed.massive.com/stocks" {
		t.Fatalf("delayed: %v %v", u, err)
	}
	if _, err := exg.dataURL(map[string]interface{}{banexg.ParamFeed: "x"}); err == nil {
		t.Fatal("bad feed accepted")
	}
	if _, err := candleSymbols([][2]string{{"AAPL.US", "5m"}}); err == nil {
		t.Fatal("only 1m bars are streamed")
	}
	if exg.WsMaxConns != 1 {
		t.Fatal("one websocket connection per asset class")
	}
}

func TestHasApi(t *testing.T) {
	exg := newExg(t, nil)
	if !exg.HasApi(banexg.ApiFetchOHLCV, "") || !exg.HasApi(banexg.ApiWatchTrades, "") || exg.HasApi(banexg.ApiCreateOrder, "") || exg.HasApi(banexg.ApiFetchBalance, "") {
		t.Fatal("capability table")
	}
}

func TestTickerHours(t *testing.T) {
	m := parseTicker(&RefTicker{Ticker: "AAPL", Active: true})
	if m.TimeZone != banexg.TZNewYork || len(m.Sessions) != 4 || m.Sessions[0] != (banexg.SessionSpec{Kind: banexg.SessionNight, Days: 31, Start: 1260, End: 1680}) ||
		m.Sessions[1] != (banexg.SessionSpec{Kind: banexg.SessionPre, Start: 240, End: 570}) ||
		m.Sessions[2] != (banexg.SessionSpec{Kind: banexg.SessionRegular, Start: 570, End: 960}) ||
		m.Sessions[3] != (banexg.SessionSpec{Kind: banexg.SessionPost, Start: 960, End: 1200}) {
		t.Fatalf("hours: %s %v", m.TimeZone, m.Sessions)
	}
}

// With only until the default limit still applies: the latest bars, not the whole history up to until.
func TestOHLCVOnlyUntilIsBounded(t *testing.T) {
	exg, reqs := stubServer(t, stub{"/v2/aggs/ticker/AAPL/range/1/day/" + firstDay + "/2020-01-10": `{"status":"OK","results":[]}`})
	_, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 0, map[string]interface{}{banexg.ParamUntil: banexg.DateMS("2020-01-10", banexg.NYLoc)})
	if err != nil || len(*reqs) != 1 || !strings.Contains(lastReq(reqs).Query, "sort=desc") {
		t.Fatalf("%v %v", err, *reqs)
	}
}
