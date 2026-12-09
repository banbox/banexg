package tushare

import (
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// fetchAdj returns the cumulative adjustment factors of a market for trade dates startDay..endDay (YYYYMMDD,
// either may be empty), ascending.
func (e *Tushare) fetchAdj(caller string, market *banexg.Market, startDay, endDay string) ([]*banexg.AdjFactor, *errs.Error) {
	method := adjApis[market.Asset]
	if method == "" {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tushare has no adjustment factors for %s", market.Asset)
	}
	args := map[string]interface{}{"ts_code": market.ID}
	if startDay != "" {
		args["start_date"] = startDay
	}
	if endDay != "" {
		args["end_date"] = endDay
	}
	rows, err := e.fetchBack(caller, method, args, adjFields, "trade_date", dayLayout, 24*time.Hour, 0)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.AdjFactor, 0, len(rows))
	for _, r := range rows {
		if ts := parseCn(dayLayout, str(r, "trade_date")); ts > 0 {
			res = append(res, &banexg.AdjFactor{Time: ts, Factor: num(r, "adj_factor")})
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res, nil
}

// FetchAdjFactors returns Tushare's own cumulative backward factors (adj_factor, fund_adj for ETFs), one per trade
// date in [since, until]: post-adjusted price = raw price * Factor. since<=0 / until<=0 mean unbounded.
func (e *Tushare) FetchAdjFactors(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.AdjFactor, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var startDay, endDay string
	if since > 0 {
		startDay = cnTime(since, dayLayout)
	}
	if until > 0 {
		endDay = cnTime(until, dayLayout)
	}
	return e.fetchAdj("FetchAdjFactors", market, startDay, endDay)
}

// FetchCorpActions returns the implemented cash dividends and bonus/capitalization issues of a stock from
// `dividend`, with ex-date in [since, until]. A row with both yields a dividend and a split action. Cash is the
// pre-tax dividend per share (cash_div_tax, the basis of the ex-dividend price); a split has Ratio 1+stk_div
// (new shares per old share, bonus and capitalization together). Rights issues (配股) are not in this interface.
func (e *Tushare) FetchCorpActions(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.CorpAction, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Asset != banexg.AssetStock {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tushare dividends only exist for stocks, not %s", market.Asset)
	}
	args["ts_code"] = market.ID
	rows, err := e.query("FetchCorpActions", MethodDividend, args, divFields)
	if err != nil {
		return nil, err
	}
	var res []*banexg.CorpAction
	for _, r := range rows {
		exTime := parseCn(dayLayout, str(r, "ex_date")) // only implemented plans have an ex-date
		if exTime <= 0 || exTime < since || until > 0 && exTime > until {
			continue
		}
		act := func(typ string) *banexg.CorpAction {
			return &banexg.CorpAction{Symbol: market.Symbol, Type: typ, ExTime: exTime, Currency: currency, Info: banexg.InfoOf(r),
				PayTime: parseCn(dayLayout, str(r, "pay_date"))}
		}
		if cash := num(r, "cash_div_tax"); cash > 0 {
			a := act(banexg.CorpDividend)
			a.Cash = cash
			res = append(res, a)
		}
		if stk := num(r, "stk_div"); stk > 0 {
			a := act(banexg.CorpSplit)
			a.Ratio = 1 + stk
			res = append(res, a)
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].ExTime < res[j].ExTime })
	return res, nil
}

// calExchanges maps an exchange code or MIC to the trade_cal exchange. The three A-share exchanges share one
// calendar (the docs say BSE follows SSE and SZSE).
var calExchanges = map[string]string{"SSE": "SSE", "XSHG": "SSE", "SZSE": "SZSE", "XSHE": "SZSE", "BSE": "SSE", "BJSE": "SSE"}

// FetchCalendar returns the trading days in [startMS, endMS] from trade_cal. market is a symbol or an exchange
// (XSHG, XSHE, BJSE, or SSE, SZSE, BSE; empty = SSE). Each day has the two continuous sessions 09:30-11:30 and
// 13:00-15:00 Beijing time (the auctions are not listed); A-shares have no half days. startMS<=0 means one year
// before endMS, endMS<=0 means now. The range is requested one year at a time.
func (e *Tushare) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	exchange, ok := calExchanges[strings.ToUpper(market)]
	if !ok && market != "" {
		if _, err := e.LoadMarkets(false, nil); err != nil {
			return nil, err
		}
		m, err := e.GetMarket(market)
		if err != nil {
			return nil, err
		}
		if exchange, ok = calExchanges[m.ExgReal]; !ok {
			return nil, errs.NewMsg(errs.CodeNotSupport, "no trading calendar for %s", market)
		}
	}
	if exchange == "" {
		exchange = "SSE"
	}
	if endMS <= 0 {
		endMS = e.MilliSeconds()
	}
	if startMS <= 0 {
		startMS = time.UnixMilli(endMS).In(cnLoc).AddDate(-1, 0, 0).UnixMilli()
	}
	var res []*banexg.TradingDay
	for from := time.UnixMilli(startMS).In(cnLoc); from.UnixMilli() <= endMS; from = from.AddDate(1, 0, 0) {
		to := min(from.AddDate(1, 0, -1).UnixMilli(), endMS)
		args := utils.SafeParams(params)
		args["exchange"], args["is_open"] = exchange, "1"
		args["start_date"], args["end_date"] = from.Format(dayLayout), cnTime(to, dayLayout)
		rows, err := e.query("FetchCalendar", MethodTradeCal, args, "exchange,cal_date,is_open")
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if day := parseCn(dayLayout, str(r, "cal_date")); day > 0 && str(r, "is_open") == "1" {
				res = append(res, tradingDay(day))
			}
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Date < res[j].Date })
	return res, nil
}

func tradingDay(dayMS int64) *banexg.TradingDay {
	d := &banexg.TradingDay{Date: cnTime(dayMS, isoLayout)}
	for _, s := range banexg.MicOf("XSHG").Sessions {
		d.Sessions = append(d.Sessions, &banexg.TradingSession{Kind: banexg.SessionRegular, Start: dayMS + int64(s.Start)*60000, End: dayMS + int64(s.End)*60000})
	}
	return d
}

// statements maps banexg statement names to Tushare interfaces.
var statements = map[string]string{banexg.FinIncome: MethodIncome, banexg.FinBalance: MethodBalance, banexg.FinCashflow: MethodCashflow}

// FetchFinReports returns financial statements (income, balance, cashflow; default report_type 1, the consolidated
// statement, override with params["report_type"]) or, for statement "valuation", daily_basic snapshots, ascending
// by EndTime. since filters EndTime; without since the latest `limit` are returned.
//   - period "annual" keeps fiscal year reports (end_date MMDD 1231); "quarter" or "" keeps every report, whose
//     figures are cumulative from the start of the fiscal year (Q1, H1, 9M, FY) as Tushare publishes them.
//     "ttm" (income and cashflow only) is derived locally by banexg.TTMReports from the cumulative figures: the
//     sum of the last four single quarters at each period end that has them. Valuation snapshots ignore period
//     (Period "daily"; they carry pe_ttm and ps_ttm).
//   - PubTime is the later of ann_date and f_ann_date, taken at the end of that day, because Tushare gives dates
//     only; valuation snapshots are public from 17:00 of the trade date. Where a period was restated, the record
//     with the latest announcement wins.
//   - Items holds all numeric columns in source units (CNY for statements; 万股/万元 for valuation shares and
//     market values, percent for ratios).
func (e *Tushare) FetchFinReports(symbol, statement, period string, since int64, limit int, params map[string]interface{}) ([]*banexg.FinReport, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Asset != banexg.AssetStock {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tushare fundamentals only exist for stocks, not %s", market.Asset)
	}
	args["ts_code"] = market.ID
	var reports []*banexg.FinReport
	if statement == banexg.FinValuation {
		if since > 0 {
			args["start_date"] = cnTime(since, dayLayout)
		}
		backLimit := 0
		if since <= 0 {
			backLimit = limit
		}
		rows, err := e.fetchBack("FetchFinReports", MethodDailyBasic, args, basicField, "trade_date", dayLayout, 24*time.Hour, backLimit)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			day := parseCn(dayLayout, str(r, "trade_date"))
			reports = append(reports, newReport(market, statement, periodDaily, day, day+valuationFinHour*3600000, r))
		}
	} else {
		method, ok := statements[statement]
		if !ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid statement %q", statement)
		}
		if period != periodAnnual && period != periodQuarter && period != periodTTM && period != "" {
			return nil, errs.NewMsg(errs.CodeNotSupport, "tushare has no %q statements, use %q, %q or %q", period, periodAnnual, periodQuarter, periodTTM)
		}
		if period == periodTTM && statement == banexg.FinBalance {
			return nil, errs.NewMsg(errs.CodeNotSupport, "balance sheets are point-in-time: there is no ttm")
		}
		if _, ok := args[paramReportType]; !ok {
			args[paramReportType] = reportTypeDefault
		}
		rows, err := e.query("FetchFinReports", method, args, "")
		if err != nil {
			return nil, err
		}
		reports = dedupReports(market, statement, period, rows)
		if period == periodTTM {
			sort.SliceStable(reports, func(i, j int) bool { return reports[i].EndTime < reports[j].EndTime })
			reports = banexg.TTMReports(reports, true)
		}
	}
	sort.SliceStable(reports, func(i, j int) bool { return reports[i].EndTime < reports[j].EndTime })
	if since > 0 {
		reports = reports[sort.Search(len(reports), func(i int) bool { return reports[i].EndTime >= since }):]
	}
	return utils.Clip(reports, since <= 0, limit), nil
}

func newReport(market *banexg.Market, statement, period string, endTime, pubTime int64, r Row) *banexg.FinReport {
	items := make(map[string]float64, len(r))
	for k, v := range r {
		if f, ok := v.(float64); ok {
			items[k] = f
		}
	}
	return &banexg.FinReport{Symbol: market.Symbol, Statement: statement, Period: period, EndTime: endTime, PubTime: pubTime,
		Currency: currency, Items: items, Info: banexg.InfoOf(r)}
}

// dedupReports builds one report per period from statement rows; Tushare repeats a period when it was restated
// or updated, so the row announced last (then update_flag 1) is kept.
func dedupReports(market *banexg.Market, statement, period string, rows []Row) []*banexg.FinReport {
	byEnd := make(map[int64]*banexg.FinReport)
	flags := make(map[int64]string)
	for _, r := range rows {
		endDate := str(r, "end_date")
		end := parseCn(dayLayout, endDate)
		if end <= 0 || period == periodAnnual && !strings.HasSuffix(endDate, "1231") {
			continue
		}
		pub := max(parseCn(dayLayout, str(r, "ann_date")), parseCn(dayLayout, str(r, "f_ann_date"))) + dayMS
		kind := periodQuarter
		if strings.HasSuffix(endDate, "1231") {
			kind = periodAnnual
		}
		old := byEnd[end]
		if old != nil && (pub < old.PubTime || pub == old.PubTime && str(r, "update_flag") < flags[end]) {
			continue
		}
		byEnd[end], flags[end] = newReport(market, statement, kind, end, pub, r), str(r, "update_flag")
	}
	res := make([]*banexg.FinReport, 0, len(byEnd))
	for _, rep := range byEnd {
		res = append(res, rep)
	}
	return res
}
