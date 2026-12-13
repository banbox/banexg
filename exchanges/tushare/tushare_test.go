package tushare

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

type recorded struct {
	API    string
	Token  string
	Params map[string]interface{}
	Fields string
}

// stubServer serves testdata/<api_name>.json (an empty table when absent) and records every request.
// override maps an api name to a raw response body.
func stubServer(t *testing.T, override map[string]string) (*Tushare, *[]recorded) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			APIName string                 `json:"api_name"`
			Token   string                 `json:"token"`
			Params  map[string]interface{} `json:"params"`
			Fields  string                 `json:"fields"`
		}
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		reqs = append(reqs, recorded{req.APIName, req.Token, req.Params, req.Fields})
		mu.Unlock()
		out := `{"code":0,"msg":null,"data":{"fields":[],"items":[]}}`
		if v, ok := override[req.APIName]; ok {
			out = v
		} else if b, err := os.ReadFile("testdata/" + req.APIName + ".json"); err == nil {
			out = string(b)
		}
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "tok", banexg.OptProxy: "no",
		banexg.OptRetries: map[string]int{"FetchOHLCV": 0}})
	if err != nil {
		t.Fatal(err)
	}
	exg.RateLimit = 1
	exg.Hosts.Prod[HostMain] = srv.URL
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, &reqs
}

func last(reqs *[]recorded) recorded { return (*reqs)[len(*reqs)-1] }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestMarkets(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	if r := (*reqs)[0]; r.API != MethodStockBasic || r.Token != "tok" || r.Params["list_status"] != "L" || !strings.Contains(r.Fields, "list_date") {
		t.Fatalf("first request: %+v", r)
	}
	for _, c := range []struct {
		sym, mic       string
		step, min, tck float64
		board          string
		limit          float64
	}{
		{"000001.SZ", "XSHE", 100, 100, 0.01, banexg.BoardMain, 0.1}, {"600519.SH", "XSHG", 100, 100, 0.01, banexg.BoardMain, 0.1},
		{"688981.SH", "XSHG", 1, 200, 0.01, banexg.BoardSTAR, 0.2}, {"430047.BJ", "BJSE", 1, 100, 0.01, banexg.BoardBSE, 0.3},
	} {
		m, err := exg.GetMarket(c.sym)
		if err != nil {
			t.Fatal(err)
		}
		if m.ExgReal != c.mic || m.Asset != banexg.AssetStock || m.Quote != "CNY" || m.Base+"."+strings.Split(c.sym, ".")[1] != c.sym ||
			m.Precision.Amount != 1 || m.Limits.Amount.Min != c.min || m.Precision.Price != c.tck || !m.Active || !m.Spot {
			t.Fatalf("%s: %+v %+v", c.sym, m, m.Precision)
		}
		// amounts are shares (step 1); the lot is the step of buy orders; the minimum order (STAR 200, BSE 100) is Limits.Amount.Min and Rules.MinBuyQty
		if m.Stock == nil || m.Stock.LotSize != c.step || m.Stock.Board != c.board {
			t.Fatalf("%s stock spec %+v", c.sym, m.Stock)
		}
		r := m.Rules
		if r == nil || r.MinBuyQty != c.min || r.BuyQtyStep != c.step || r.LimitUpPct != c.limit || r.PriceLimit != banexg.TriYes ||
			r.ShortSell != banexg.TriNo || r.OddLot != banexg.OddLotCloseAll || r.StampDuty != banexg.TriYes {
			t.Fatalf("%s rules %+v", c.sym, r)
		}
		if n, ok := r.SellLock(); !ok || n != 1 {
			t.Fatalf("%s is T+1", c.sym)
		}
		if len(m.Sessions) != 2 || m.Sessions[0].Start != 570 || m.Sessions[0].End != 690 || m.Created <= 0 {
			t.Fatalf("%s times: %v created %d", c.sym, m.Sessions, m.Created)
		}
	}
}

// TestMarketNames: the zh name comes from `name`, the en name from `enname` when the row has one.
func TestMarketNames(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	if r := (*reqs)[0]; !strings.Contains(r.Fields, "enname") {
		t.Fatalf("stock_basic fields %q lack enname", r.Fields)
	}
	for sym, want := range map[string]map[string]string{
		"000001.SZ": {banexg.LangZh: "平安银行", banexg.LangEn: "Ping An Bank Co., Ltd."},
		"688981.SH": {banexg.LangZh: "中芯国际"}, // null enname: no en entry
		"430047.BJ": {banexg.LangZh: "诺思兰德"}, // empty enname
	} {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Names) != len(want) {
			t.Fatalf("%s names = %v, want %v", sym, m.Names, want)
		}
		for lang, name := range want {
			if m.NameIn(lang) != name {
				t.Fatalf("%s %s = %q, want %q", sym, lang, m.NameIn(lang), name)
			}
		}
	}
}

func TestOHLCV(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	ks, err := exg.FetchOHLCV("000001.SZ", "1d", 0, 3, nil)
	if err != nil || len(ks) != 3 {
		t.Fatalf("%v %v", err, ks)
	}
	r := last(reqs)
	if r.API != MethodDaily || r.Params["ts_code"] != "000001.SZ" || r.Fields != barFields {
		t.Fatalf("request %+v", r)
	}
	k := ks[2] // newest bar last
	if k.Time != 1531843200000 || k.Close != 8.70 || !near(k.Volume, 52515277) || !near(k.Quote, 460697377) {
		t.Fatalf("kline %+v", k)
	}
	if ks[0].Time >= ks[1].Time {
		t.Fatal("not ascending")
	}
	// since: first bars on or after it, bounded by limit
	since := ks[1].Time
	ks, err = exg.FetchOHLCV("000001.SZ", "1d", since, 1, map[string]interface{}{banexg.ParamUntil: ks[2].Time})
	if err != nil || len(ks) != 1 || ks[0].Time != since {
		t.Fatalf("since: %v %v", err, ks)
	}
	if p := last(reqs).Params; p["start_date"] != "20180717" || p["end_date"] != "20180718" {
		t.Fatalf("range params %v", p)
	}
	if _, err = exg.FetchOHLCV("000001.SZ", "3d", 0, 1, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("timeframe err %v", err)
	}
}

func TestAdjust(t *testing.T) {
	// synthetic factors: a 2-for-1 bonus effective on 20180716 (the sample has constant factors)
	adj := `{"code":0,"msg":null,"data":{"fields":["ts_code","trade_date","adj_factor"],"items":[
["000001.SZ","20180718",2.0],["000001.SZ","20180717",2.0],["000001.SZ","20180716",2.0],["000001.SZ","20180713",1.0]]}}`
	exg, reqs := stubServer(t, map[string]string{MethodAdjFactor: adj})
	raw, _ := exg.FetchOHLCV("000001.SZ", "1d", 0, 4, nil)
	for mode, want := range map[string][4]float64{
		banexg.AdjPost: {8.88, 8.73 * 2, 8.72 * 2, 8.70 * 2},
		banexg.AdjPre:  {8.88 / 2, 8.73, 8.72, 8.70},
	} {
		ks, err := exg.FetchOHLCV("000001.SZ", "1d", 0, 4, map[string]interface{}{banexg.ParamAdjust: mode})
		if err != nil || len(ks) != 4 {
			t.Fatal(err)
		}
		for i, k := range ks {
			if !near(k.Close, want[i]) || k.Volume != raw[i].Volume {
				t.Fatalf("%s bar %d close %v want %v", mode, i, k.Close, want[i])
			}
		}
	}
	if r := last(reqs); r.API != MethodAdjFactor || r.Params["start_date"] != "20180713" || r.Params["end_date"] != "20180718" {
		t.Fatalf("adj request %+v", r)
	}
	if _, err := exg.FetchOHLCV("000001.SZ", "1d", 0, 1, map[string]interface{}{banexg.ParamAdjust: "x"}); err == nil {
		t.Fatal("invalid adjust accepted")
	}
	fs, err := exg.FetchAdjFactors("000001.SZ", 0, 0, nil)
	if err != nil || len(fs) != 4 || fs[0].Factor != 1 || fs[3].Factor != 2 || fs[0].Time >= fs[3].Time {
		t.Fatalf("factors %v %v", err, fs)
	}
}

func TestWeeklyAndMinutes(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{MethodStockBasic: `{"code":0,"msg":null,"data":{"fields":["ts_code","market","list_status"],"items":[
["000001.SZ","主板","L"],["600000.SH","主板","L"]]}}`})
	ks, err := exg.FetchOHLCV("000001.SZ", "1w", 0, 2, nil)
	if err != nil || len(ks) != 2 {
		t.Fatalf("%v %v", err, ks)
	}
	// 20181019 is a Friday: the week starts on Monday 20181015 (Beijing, 00:00)
	if ks[0].Time != 1539532800000 || !near(ks[0].Volume, 723531955) {
		t.Fatalf("weekly %+v", ks[0])
	}
	ks, err = exg.FetchOHLCV("600000.SH", "1m", 0, 10, nil)
	if err != nil || len(ks) != 4 {
		t.Fatalf("%v %v", err, ks)
	}
	if p := last(reqs).Params; last(reqs).API != MethodStkMins || p["freq"] != "1min" {
		t.Fatalf("minute request %+v", last(reqs))
	}
	// bar stamped by its open: the 15:00 row is the 14:59 bar; volume in shares and amount in CNY as delivered
	if got := cnTime(ks[3].Time, minLayout); got != "2023-08-25 14:59:00" || ks[3].Volume != 235500 || ks[3].Quote != 1660275 {
		t.Fatalf("last minute bar %s %+v", got, ks[3])
	}
	if got := cnTime(ks[1].Time, minLayout); got != "2023-08-25 09:30:00" {
		t.Fatalf("09:31 row stamped %s", got)
	}
	if _, err = exg.FetchOHLCV("600000.SH", "1w", 0, 1, map[string]interface{}{banexg.ParamAdjust: "x"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestPagingBack(t *testing.T) {
	// a full page forces a second request with end_date before the oldest row
	small := pageCaps[MethodDaily]
	pageCaps[MethodDaily] = 4
	t.Cleanup(func() { pageCaps[MethodDaily] = small })
	exg, reqs := stubServer(t, nil)
	n := len(*reqs)
	ks, err := exg.FetchOHLCV("000001.SZ", "1d", 0, 8, nil)
	if err != nil || len(ks) != 8 { // the stub returns the same 4 rows for both pages
		t.Fatalf("%v %d", err, len(ks))
	}
	if r := (*reqs)[n+1]; r.Params["end_date"] != "20180712" {
		t.Fatalf("second page %+v", r)
	}
}

func TestCorpActions(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{MethodStockBasic: `{"code":0,"msg":null,"data":{"fields":["ts_code","market","list_status"],"items":[["600848.SH","主板","L"]]}}`})
	acts, err := exg.FetchCorpActions("600848.SH", 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if last(reqs).API != MethodDividend || last(reqs).Params["ts_code"] != "600848.SH" {
		t.Fatalf("request %+v", last(reqs))
	}
	// the plan without ex_date is skipped; 3 rows give a dividend 2016, a split 2018, and dividend+split 1997
	if len(acts) != 4 {
		t.Fatalf("%d actions", len(acts))
	}
	if a := acts[0]; a.Type != banexg.CorpDividend || a.Cash != 0.5 || a.Ratio != 0 || a.Symbol != "600848.SH" {
		t.Fatalf("first %+v", a)
	}
	if a := acts[1]; a.Type != banexg.CorpSplit || !near(a.Ratio, 1.1) || a.ExTime != acts[0].ExTime {
		t.Fatalf("second %+v", a)
	}
	if a := acts[3]; a.Type != banexg.CorpSplit || a.Ratio != 1.1 || a.PayTime != a.ExTime || a.Currency != "CNY" {
		t.Fatalf("last %+v", a)
	}
	until := acts[1].ExTime
	if got, _ := exg.FetchCorpActions("600848.SH", 0, until, nil); len(got) != 2 {
		t.Fatalf("until filter: %d", len(got))
	}
}

func TestCalendar(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	start, end := parseCn(dayLayout, "20180101"), parseCn(dayLayout, "20180108")
	days, err := exg.FetchCalendar("XSHG", start, end, nil)
	if err != nil || len(days) != 5 {
		t.Fatalf("%v %v", err, days)
	}
	if p := last(reqs).Params; last(reqs).API != MethodTradeCal || p["exchange"] != "SSE" || p["start_date"] != "20180101" || p["end_date"] != "20180108" {
		t.Fatalf("request %+v", last(reqs))
	}
	d := days[0]
	if d.Date != "2018-01-02" || d.HalfDay || len(d.Sessions) != 2 || d.Sessions[0].Kind != banexg.SessionRegular ||
		cnTime(d.Sessions[0].Start, minLayout) != "2018-01-02 09:30:00" || cnTime(d.Sessions[1].End, minLayout) != "2018-01-02 15:00:00" {
		t.Fatalf("day %+v", d)
	}
	if err = banexg.CheckCalendar(days, cnLoc); err != nil {
		t.Fatal(err)
	}
	// both bounds are dates: a start late in the day and an end at midnight still include the last date
	days, err = exg.FetchCalendar("SSE", start+20*3600000, end, nil)
	if err != nil || len(days) != 5 || days[4].Date != "2018-01-08" {
		t.Fatalf("last day dropped: %v %v", err, days)
	}
	if _, err = exg.FetchCalendar("XNYS", start, end, nil); err == nil {
		t.Fatal("an unknown market must fail")
	}
	// a symbol resolves to its exchange; a range over a year boundary is requested in yearly chunks
	n := len(*reqs)
	if _, err = exg.FetchCalendar("000001.SZ", parseCn(dayLayout, "20171201"), parseCn(dayLayout, "20190301"), nil); err != nil {
		t.Fatal(err)
	}
	if got := (*reqs)[n:]; len(got) != 2 || got[0].Params["exchange"] != "SZSE" || got[1].Params["start_date"] != "20181201" {
		t.Fatalf("chunks %+v", got)
	}
	// exactly one year apart with a later time of day at the start: the end date is its own chunk, not lost
	n = len(*reqs)
	if _, err = exg.FetchCalendar("XSHG", parseCn(dayLayout, "20171201")+12*3600000, parseCn(dayLayout, "20181201"), nil); err != nil {
		t.Fatal(err)
	}
	if got := (*reqs)[n:]; len(got) != 2 || got[0].Params["end_date"] != "20181130" || got[1].Params["start_date"] != "20181201" || got[1].Params["end_date"] != "20181201" {
		t.Fatalf("year boundary chunks %+v", got)
	}
}

func TestPriceLimits(t *testing.T) {
	body := `{"code":0,"data":{"fields":["trade_date","ts_code","pre_close","up_limit","down_limit"],"items":[
["20180719","000001.SZ",8.70,9.57,7.83],["20180718","000001.SZ",8.72,9.59,7.85]]}}`
	exg, reqs := stubServer(t, map[string]string{MethodStkLimit: body})
	var _ banexg.PriceLimitFetcher = exg
	got, err := exg.FetchPriceLimits("000001.SZ", parseCn(dayLayout, "20180718"), 0, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", err, got)
	}
	if r := last(reqs); r.API != MethodStkLimit || r.Params["ts_code"] != "000001.SZ" || r.Params["start_date"] != "20180718" || !strings.Contains(r.Fields, "pre_close") {
		t.Fatalf("request %+v", r)
	}
	if a := got[0]; a.Symbol != "000001.SZ" || a.Time != parseCn(dayLayout, "20180718") || a.Upper != 9.59 || a.Lower != 7.85 || a.PrevClose != 8.72 || got[1].Upper != 9.57 {
		t.Fatalf("limits %+v %+v", got[0], got[1])
	}
	if got, err = exg.FetchPriceLimits("000001.SZ", 0, 1, nil); err != nil || len(got) != 1 || got[0].Upper != 9.57 {
		t.Fatalf("latest %v %v", err, got)
	}
}

func TestFinDictionary(t *testing.T) {
	stocks := `{"code":0,"data":{"fields":["ts_code","market","list_status"],"items":[["600000.SH","主板","L"]]}}`
	head := `"ts_code","ann_date","f_ann_date","end_date","update_flag"`
	row := `"600000.SH","20180428","20180428","20171231","1"`
	exg, _ := stubServer(t, map[string]string{MethodStockBasic: stocks,
		MethodIncome:     `{"code":0,"data":{"fields":[` + head + `,"total_revenue","revenue","oper_cost","n_income","n_income_attr_p","total_profit"],"items":[[` + row + `,110,100,60,22,20,30]]}}`,
		MethodBalance:    `{"code":0,"data":{"fields":[` + head + `,"total_assets","total_liab","total_hldr_eqy_exc_min_int","total_hldr_eqy_inc_min_int","money_cap"],"items":[[` + row + `,1000,600,380,400,50]]}}`,
		MethodCashflow:   `{"code":0,"data":{"fields":[` + head + `,"n_cashflow_act","c_pay_acq_const_fiolta","c_pay_dist_dpcp_int_exp"],"items":[[` + row + `,90,25,7]]}}`,
		MethodDailyBasic: `{"code":0,"data":{"fields":["ts_code","trade_date","pe_ttm","dv_ratio","dv_ttm","total_share","total_mv"],"items":[["600000.SH","20180726",8.5,2.5,3.1,2935208.04,26709.39]]}}`})
	get := func(statement string) map[string]float64 {
		reps, err := exg.FetchFinReports("600000.SH", statement, "", 0, 0, nil)
		if err != nil || len(reps) != 1 {
			t.Fatalf("%s: %v %v", statement, err, reps)
		}
		return reps[0].Items
	}
	in := get(banexg.FinIncome)
	if in[banexg.FinRevenue] != 100 || in["total_revenue"] != 110 || in[banexg.FinCostOfRevenue] != 60 || in[banexg.FinNetIncome] != 20 ||
		in[banexg.FinNetIncomeTotal] != 22 || in[banexg.FinPretaxIncome] != 30 {
		t.Fatalf("income %v", in)
	}
	if _, ok := in["n_income"]; ok {
		t.Fatal("mapped columns leave their source name")
	}
	bal := get(banexg.FinBalance)
	if bal[banexg.FinTotalAssets] != 1000 || bal[banexg.FinTotalLiabilities] != 600 || bal[banexg.FinEquity] != 380 || bal[banexg.FinTotalEquity] != 400 || bal["money_cap"] != 50 {
		t.Fatalf("balance %v", bal)
	}
	cf := get(banexg.FinCashflow)
	if cf[banexg.FinCashFromOps] != 90 || cf[banexg.FinCapex] != -25 || cf["c_pay_dist_dpcp_int_exp"] != 7 {
		t.Fatalf("cashflow %v", cf)
	}
	val := get(banexg.FinValuation)
	if val[banexg.FinPETTM] != 8.5 || !near(val[banexg.FinDividendYield], 0.031) || val["dv_ratio"] != 2.5 ||
		!near(val[banexg.FinSharesTotal], 29352080400) || !near(val[banexg.FinMarketCap], 267093900) {
		t.Fatalf("valuation %v", val)
	}
}

func TestFinReports(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{MethodStockBasic: `{"code":0,"msg":null,"data":{"fields":["ts_code","market","list_status"],"items":[["600000.SH","主板","L"],["600230.SH","主板","L"]]}}`})
	reps, err := exg.FetchFinReports("600000.SH", banexg.FinIncome, "", 0, 0, nil)
	if err != nil || len(reps) != 3 {
		t.Fatalf("%v %d", err, len(reps))
	}
	if r := last(reqs); r.API != MethodIncome || r.Params["report_type"] != "1" || r.Params["ts_code"] != "600000.SH" {
		t.Fatalf("request %+v", r)
	}
	if reps[0].EndTime >= reps[1].EndTime || reps[0].Period != "annual" || reps[2].Period != "quarter" {
		t.Fatalf("order/period %+v %+v", reps[0], reps[2])
	}
	// the duplicated 20171231 row is merged; published on 2018-04-28, visible from the end of that day
	if r := reps[1]; r.Items[banexg.FinEPSBasic] != 1.84 || r.Items[banexg.FinEPSDiluted] != 1.84 || r.PubTime != parseCn(dayLayout, "20180429") || r.Currency != "CNY" || r.Symbol != "600000.SH" {
		t.Fatalf("report %+v", r)
	}
	annual, _ := exg.FetchFinReports("600000.SH", banexg.FinIncome, "annual", 0, 1, nil)
	if len(annual) != 1 || annual[0].EndTime != parseCn(dayLayout, "20171231") {
		t.Fatalf("annual %+v", annual)
	}
	if _, err = exg.FetchFinReports("600000.SH", banexg.FinBalance, "ttm", 0, 1, nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("ttm err %v", err)
	}
	val, err := exg.FetchFinReports("600230.SH", banexg.FinValuation, "", 0, 5, nil)
	if err != nil || len(val) != 1 {
		t.Fatalf("%v %v", err, val)
	}
	// percentages become decimals under the standard names, unmapped columns keep name and unit
	if v := val[0]; !near(v.Items[banexg.FinTurnoverRate], 0.024584) || v.Items[banexg.FinPB] != 3.7203 || v.Items["volume_ratio"] != 0.72 || v.Items["close"] != 9.1 {
		t.Fatalf("valuation items %+v", v.Items)
	}
	if v := val[0]; v.Items["pe"] != 8.6928 || v.EndTime != parseCn(dayLayout, "20180726") || v.PubTime != v.EndTime+17*3600000 || last(reqs).API != MethodDailyBasic {
		t.Fatalf("valuation %+v", v)
	}
}

func TestErrors(t *testing.T) {
	for msg, want := range map[string]int{
		"抱歉，您每分钟最多访问该接口50次，权限的具体详情访问：https://tushare.pro/document/1?doc_id=108。": errs.CodeRateLimit,
		"抱歉，您没有接口访问权限，权限的具体详情访问：https://tushare.pro/document/1?doc_id=108。":      errs.CodeForbidden,
		"您的token不对，请确认。": errs.CodeAccKeyError,
		"参数错误":           errs.CodeInvalidRequest,
	} {
		body, _ := json.Marshal(map[string]interface{}{"code": 40203, "msg": msg, "data": nil})
		exg, _ := stubServer(t, map[string]string{MethodDaily: string(body)})
		_, err := exg.FetchOHLCV("000001.SZ", "1d", 0, 1, nil)
		if err == nil || err.Code != want {
			t.Fatalf("%s: got %v want %d", msg, err, want)
		}
	}
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.LoadMarkets(false, nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("no token: %v", err)
	}
}

func TestMarketStatus(t *testing.T) {
	basic := `{"code":0,"data":{"fields":["ts_code","name","list_status","list_date"],"items":[
["000001.SZ","平安银行","L","19910403"],["600001.SH","*ST某某","L","20010101"],["600002.SH","ST某某","L","20010101"],
["600003.SH","某某退","L","20010101"],["600004.SH","某某","P","20010101"],["600005.SH","某某","L","20010101"],["600006.SH","S*ST某某","L","20010101"]]}}`
	suspend := `{"code":0,"data":{"fields":["ts_code","trade_date","suspend_type"],"items":[["600005.SH","20180718","S"],["600002.SH","20180718","S"]]}}`
	exg, reqs := stubServer(t, map[string]string{MethodStockBasic: basic, MethodSuspend: suspend})
	for sym, want := range map[string]struct {
		status string
		active bool
	}{
		"000001.SZ": {"", true}, "600001.SH": {banexg.StatusRisk, true}, "600002.SH": {banexg.StatusSuspended, false},
		"600003.SH": {banexg.StatusDelisting, true}, "600004.SH": {banexg.StatusSuspended, false},
		"600005.SH": {banexg.StatusSuspended, false}, "600006.SH": {banexg.StatusRisk, true},
	} {
		m, err := exg.GetMarket(sym)
		if err != nil || m.Status != want.status || m.Active != want.active {
			t.Errorf("%s: %v status %q active %v, want %+v", sym, err, m.Status, m.Active, want)
		}
	}
	for _, r := range *reqs {
		if r.API == MethodSuspend && (r.Params["suspend_type"] != "S" || r.Params["trade_date"] == "") {
			t.Fatalf("suspend_d request %+v", r)
		}
	}
}

func TestTickerLimits(t *testing.T) {
	daily := `{"code":0,"data":{"fields":["ts_code","trade_date","open","high","low","close","vol","amount","pre_close","change","pct_chg"],"items":[
["000001.SZ","20180718",8.75,8.85,8.69,8.70,525152.77,460697.377,8.72,-0.02,-0.2294]]}}`
	exg, reqs := stubServer(t, map[string]string{MethodDaily: daily})
	tk, err := exg.FetchTicker("000001.SZ", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Symbol != "000001.SZ" || tk.Close != 8.70 || tk.Last != 8.70 || tk.PreviousClose != 8.72 || !near(tk.Change, -0.02) ||
		!near(tk.BaseVolume, 52515277) || tk.UpperLimit != 9.59 || tk.LowerLimit != 7.85 || tk.TimeStamp != 1531843200000 {
		t.Fatalf("ticker %+v", tk)
	}
	if r := last(reqs); r.API != MethodStkLimit || r.Params["ts_code"] != "000001.SZ" || r.Params["trade_date"] != "20180718" {
		t.Fatalf("limit request %+v", r)
	}
	prices, err := banexgtest.PriceMap(exg, "000001.SZ", nil)
	if err != nil || prices["000001.SZ"] != 8.70 {
		t.Fatalf("price %v %v", prices, err)
	}
}

// ttm is derived from the cumulative (Q1, H1, 9M, FY) figures: FY17 + Q1'18 - Q1'17 at the first quarter of 2018
func TestFinReportsTTM(t *testing.T) {
	row := func(end, ann string, revenue float64) string {
		return fmt.Sprintf(`["600000.SH","%s","%s","%s","1","2",%v,"1"]`, ann, ann, end, revenue)
	}
	income := `{"code":0,"data":{"fields":["ts_code","ann_date","f_ann_date","end_date","report_type","comp_type","revenue","update_flag"],"items":[` +
		strings.Join([]string{row("20161231", "20170301", 400), row("20170331", "20170428", 100), row("20170630", "20170828", 210),
			row("20170930", "20171028", 330), row("20171231", "20180301", 460), row("20180331", "20180428", 120)}, ",") + `]}}`
	exg, _ := stubServer(t, map[string]string{MethodStockBasic: `{"code":0,"data":{"fields":["ts_code","market","list_status"],"items":[["600000.SH","主板","L"]]}}`,
		MethodIncome: income})
	reps, err := exg.FetchFinReports("600000.SH", banexg.FinIncome, "ttm", 0, 0, nil)
	if err != nil || len(reps) != 2 {
		t.Fatalf("%v %+v", err, reps)
	}
	fy, q1 := reps[0], reps[1]
	if fy.Period != "ttm" || fy.EndTime != parseCn(dayLayout, "20171231") || fy.Items["revenue"] != 460 || q1.Items["revenue"] != 480 {
		t.Fatalf("ttm %+v %+v", fy, q1)
	}
	if q1.PubTime != parseCn(dayLayout, "20180429") || fy.PubTime != parseCn(dayLayout, "20180302") {
		t.Fatalf("pub times %d %d", fy.PubTime, q1.PubTime)
	}
}

// The trading currency is the listing's curr_type: B shares are quoted in USD (Shanghai) or HKD (Shenzhen).
func TestStockCurrency(t *testing.T) {
	for cur, want := range map[string]string{"USD": "USD", "hkd": "HKD", "CNY": "CNY", "": "CNY"} {
		m := parseStock(Row{"ts_code": "900901.SH", "name": "云赛B股", "market": "主板", "curr_type": cur, "list_status": "L"})
		if m == nil || m.Quote != want || m.Settle != want || m.QuoteID != want || m.SettleID != want || m.ExgReal != "XSHG" {
			t.Fatalf("curr_type %q: %+v", cur, m)
		}
	}
	if f := parseFund(Row{"ts_code": "510300.SH", "name": "沪深300ETF", "status": "L"}); f == nil || f.Quote != "CNY" || f.Precision.Amount != 1 || f.Stock.LotSize != 100 {
		t.Fatalf("fund: %+v", f)
	}
}
