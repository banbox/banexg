package eodhd

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests call read-only endpoints with the public "demo" token (AAPL.US, TSLA.US, VTI.US, AMZN.US,
// BTC-USD.CC, EURUSD.FOREX only; any other symbol answers 403). Set EODHD_API_TOKEN to use a real token, which also
// enables the catalog and calendar tests. Run: BANEXG_LIVE=1 go test ./eodhd/ -run Live -v
func liveExchange(t *testing.T, opts map[string]interface{}) *EODHD {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	token := os.Getenv("EODHD_API_TOKEN")
	if token == "" {
		token = "demo"
	}
	o := map[string]interface{}{banexg.OptApiKey: token, banexg.OptProxy: "no"}
	for k, v := range opts {
		o[k] = v
	}
	exg, err := New(o)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return exg
}

func asc(ks []*banexg.Kline) bool {
	for i := 1; i < len(ks); i++ {
		if ks[i].Time <= ks[i-1].Time {
			return false
		}
	}
	return true
}

func TestLive_Bars(t *testing.T) {
	exg := liveExchange(t, nil)
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 30, nil)
	if err != nil || len(ks) != 30 || !asc(ks) || ks[29].High < ks[29].Low || ks[29].Volume <= 0 {
		t.Fatalf("daily latest: %v %d", err, len(ks))
	}
	since := time.Date(2020, 8, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	until := time.Date(2020, 9, 4, 0, 0, 0, 0, time.UTC).UnixMilli()
	p := func(adj string) map[string]interface{} {
		return map[string]interface{}{banexg.ParamAdjust: adj, banexg.ParamUntil: until}
	}
	raw, err := exg.FetchOHLCV("AAPL.US", "1d", since, 0, p(banexg.AdjNone))
	if err != nil || len(raw) < 8 {
		t.Fatalf("raw: %v %d", err, len(raw))
	}
	pre, err := exg.FetchOHLCV("AAPL.US", "1d", since, 0, p(banexg.AdjPre))
	post, err2 := exg.FetchOHLCV("AAPL.US", "1d", since, 0, p(banexg.AdjPost))
	if err != nil || err2 != nil || len(pre) != len(raw) || len(post) != len(raw) {
		t.Fatalf("adjusted: %v %v", err, err2)
	}
	n := len(raw) - 1
	if pre[n].Close != raw[n].Close || post[0].Close != raw[0].Close || pre[0].Close > raw[0].Close/3 || post[n].Close < raw[n].Close {
		t.Fatalf("adjust: raw %v..%v pre %v..%v post %v..%v", raw[0].Close, raw[n].Close, pre[0].Close, pre[n].Close, post[0].Close, post[n].Close)
	}
	wk, err := exg.FetchOHLCV("AAPL.US", "1w", 0, 10, nil)
	if err != nil || len(wk) != 10 || !asc(wk) || time.UnixMilli(wk[9].Time).In(locOf("AAPL.US")).Weekday() != time.Monday {
		t.Fatalf("weekly: %v %d", err, len(wk))
	}
	mo, err := exg.FetchOHLCV("AAPL.US", "1M", 0, 6, nil)
	if err != nil || len(mo) != 6 || !asc(mo) || time.UnixMilli(mo[5].Time).In(locOf("AAPL.US")).Day() != 1 {
		t.Fatalf("monthly: %v %d", err, len(mo))
	}
	fx, err := exg.FetchOHLCV("EURUSD.FOREX", "1d", 0, 5, nil)
	if err != nil || len(fx) != 5 {
		t.Fatalf("forex: %v %d", err, len(fx))
	}
}

func TestLive_Intraday(t *testing.T) {
	exg := liveExchange(t, nil)
	ks, err := exg.FetchOHLCV("AAPL.US", "5m", 0, 100, nil)
	if err != nil || len(ks) != 100 || !asc(ks) {
		t.Fatalf("5m latest: %v %d", err, len(ks))
	}
	since := ks[0].Time
	again, err := exg.FetchOHLCV("AAPL.US", "5m", since, 20, nil)
	if err != nil || len(again) != 20 || again[0].Time != since || again[0].Close != ks[0].Close {
		t.Fatalf("5m since: %v %d", err, len(again))
	}
	if q, err := exg.FetchOHLCV("AAPL.US", "15m", 0, 30, nil); err != nil || len(q) != 30 || !asc(q) {
		t.Fatalf("15m: %v %d", err, len(q))
	}
	h, err := exg.FetchOHLCV("AAPL.US", "1h", 0, 20, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre})
	if err != nil || len(h) != 20 || !asc(h) {
		t.Fatalf("1h adjusted: %v %d", err, len(h))
	}
}

func TestLive_Tickers(t *testing.T) {
	exg := liveExchange(t, nil)
	ts, err := exg.FetchTickers([]string{"AAPL.US", "TSLA.US", "VTI.US"}, nil)
	if err != nil || len(ts) != 3 || ts[1].Symbol != "TSLA.US" || ts[1].Last <= 0 || ts[1].PreviousClose <= 0 || ts[1].TimeStamp < 1e12 {
		t.Fatalf("tickers: %v %+v", err, ts)
	}
	one, err := exg.FetchTicker("AAPL.US", nil)
	if err != nil || one.Symbol != "AAPL.US" || one.Close <= 0 {
		t.Fatalf("ticker: %v %+v", err, one)
	}
	pm, err := banexgtest.PriceMap(exg, "AMZN.US", nil)
	if err != nil || pm["AMZN.US"] <= 0 {
		t.Fatalf("price: %v %v", err, pm)
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "10m", 0, 5, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("10m: %v", err)
	}
}

func TestLive_Reference(t *testing.T) {
	exg := liveExchange(t, nil)
	acts, err := exg.FetchCorpActions("AAPL.US", 0, 0, nil)
	if err != nil || len(acts) < 40 {
		t.Fatalf("actions: %v %d", err, len(acts))
	}
	var splits int
	for i, a := range acts {
		if i > 0 && a.ExTime < acts[i-1].ExTime {
			t.Fatal("actions not ascending")
		}
		if a.Type == banexg.CorpSplit {
			splits++
		}
	}
	if splits < 4 {
		t.Fatalf("AAPL splits: %d", splits)
	}
	fs, err := exg.FetchAdjFactors("AAPL.US", 0, 0, nil)
	if err != nil || len(fs) < 40 || fs[len(fs)-1].Factor <= fs[0].Factor || fs[0].Factor <= 0 {
		t.Fatalf("factors: %v %d", err, len(fs))
	}
	reps, err := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "quarter", 0, 4, nil)
	if err != nil || len(reps) != 4 || reps[0].EndTime >= reps[3].EndTime || reps[3].Items[banexg.FinRevenue] <= 0 || reps[3].PubTime <= reps[3].EndTime {
		t.Fatalf("income: %v %d", err, len(reps))
	}
	ttm, err := exg.FetchFinReports("AAPL.US", banexg.FinIncome, "ttm", 0, 2, nil)
	if err != nil || len(ttm) != 2 || ttm[1].Period != "ttm" || ttm[1].Items[banexg.FinRevenue] <= ttm[1].Items[banexg.FinNetIncome] {
		t.Fatalf("ttm: %v %+v", err, ttm)
	}
	val, err := exg.FetchFinReports("AAPL.US", banexg.FinValuation, "", 0, 0, nil)
	if err != nil || len(val) != 1 || val[0].Items[banexg.FinPETTM] <= 0 || val[0].Currency != "USD" {
		t.Fatalf("valuation: %v %+v", err, val)
	}
}

// Catalog and calendar need a paid token (the demo token answers 403 and the test skips).
func TestLive_Catalog(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptExchanges: []string{"HK"}})
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil && err.Code == errs.CodeForbidden {
		t.Skipf("catalog needs a paid token: %v", err.Short())
	}
	if err != nil {
		t.Fatal(err)
	}
	m := mars["0700.HK"]
	if m == nil || m.ExgReal != "XHKG" || m.Quote != "HKD" || m.TimeZone != "Asia/Hong_Kong" || len(m.Sessions) != 2 {
		t.Fatalf("0700.HK: %+v", m)
	}
	days, err := exg.FetchCalendar("0700.HK", 0, 0, nil)
	if err != nil || len(days) < 30 {
		t.Fatalf("calendar: %v %d", err, len(days))
	}
}
