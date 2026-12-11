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

// FetchCalendar returns the trading days from the date of startMS to the date of endMS (Beijing dates, both
// included) from trade_cal, ascending. market is a symbol or an exchange (XSHG, XSHE, BJSE, or SSE, SZSE, BSE;
// empty = SSE); a symbol without an exchange calendar (an index of a vendor) and an unknown exchange are errors.
// Each day has the two continuous sessions 09:30-11:30 and 13:00-15:00 Beijing time (the auctions are not listed);
// A-shares have no half days. startMS<=0 means one year before endMS, endMS<=0 means now. The range is requested
// one year at a time. Dates trade_cal has no rows for (beyond the published year) are not answered.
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
		if exchange, ok = calExchanges[m.CalendarMIC()]; !ok {
			return nil, errs.NewMsg(errs.CodeUnsupportMarket, "no trading calendar for %s", market)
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
	// step through dates, not instants: the time of day of startMS must not cut the last date off
	first, last := parseCn(dayLayout, cnTime(startMS, dayLayout)), cnTime(endMS, dayLayout)
	var res []*banexg.TradingDay
	for from := time.UnixMilli(first).In(cnLoc); from.Format(dayLayout) <= last; from = from.AddDate(1, 0, 0) {
		to := min(from.AddDate(1, 0, -1).Format(dayLayout), last)
		args := utils.SafeParams(params)
		args["exchange"], args["is_open"] = exchange, "1"
		args["start_date"], args["end_date"] = from.Format(dayLayout), to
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
	return banexg.NormCalendar(banexg.DateSpanOf(startMS, endMS, cnLoc).Clip(res), cnLoc)
}

// FetchPriceLimits returns the daily limit-up and limit-down prices of a stock or fund from stk_limit, ascending by
// trade date (Time is 00:00 Beijing time of the date; PrevClose is the previous close the band was computed from).
// since filters the trade date; without since the latest `limit` days are returned. params["until"] is not read:
// pass Tushare's own end_date (YYYYMMDD) to bound the range.
func (e *Tushare) FetchPriceLimits(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.PriceLimit, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Asset == banexg.AssetIndex {
		return nil, errs.NewMsg(errs.CodeNotSupport, "an index has no price limits")
	}
	args["ts_code"] = market.ID
	backLimit := limit
	if since > 0 {
		args["start_date"], backLimit = cnTime(since, dayLayout), 0
	}
	rows, err := e.fetchBack("FetchPriceLimits", MethodStkLimit, args, limitHistFields, "trade_date", dayLayout, 24*time.Hour, backLimit)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.PriceLimit, 0, len(rows))
	for _, r := range rows {
		if day := parseCn(dayLayout, str(r, "trade_date")); day > 0 {
			res = append(res, &banexg.PriceLimit{Symbol: market.Symbol, Time: day, Upper: num(r, "up_limit"), Lower: num(r, "down_limit"),
				PrevClose: num(r, "pre_close")})
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return utils.Clip(res, since <= 0, limit), nil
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
//   - Items holds all numeric columns. The columns of finDicts are stored under the standard banexg.Fin* names in
//     standard units (CNY, single shares, decimals for yields and turnover, outflows negative); every other column
//     keeps its Tushare name and unit (CNY for statements; 万股/万元 for valuation shares and market values,
//     percent for ratios).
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
		Currency: currency, Items: banexg.StdFinItems(items, finDicts[statement]), Info: banexg.InfoOf(r)}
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

// finDicts maps Tushare columns to the standard FinReport item names, by statement. Only columns whose meaning is
// the standard one are listed; the rest keep their Tushare names. Statement figures are already in CNY.
//   - income: `revenue` (营业收入) is the standard revenue, `total_revenue` (营业总收入) keeps its name.
//   - cashflow: c_pay_acq_const_fiolta (购建固定资产、无形资产和其他长期资产支付的现金) is a payment reported as a
//     positive number, so capex is its negative.
//   - valuation (daily_basic): market values are in 万元 and share counts in 万股 (x10000); turnover_rate and dv_ttm
//     are percentages (x0.01). dv_ratio (dividend yield of the last fiscal year) keeps its name and unit.
var finDicts = map[string]map[string]banexg.FinField{
	banexg.FinIncome: {
		"revenue": {Std: banexg.FinRevenue}, "oper_cost": {Std: banexg.FinCostOfRevenue}, "rd_exp": {Std: banexg.FinRDExpense},
		"operate_profit": {Std: banexg.FinOperatingIncome}, "total_profit": {Std: banexg.FinPretaxIncome},
		"income_tax": {Std: banexg.FinIncomeTax}, "n_income": {Std: banexg.FinNetIncomeTotal},
		"n_income_attr_p": {Std: banexg.FinNetIncome}, "ebit": {Std: banexg.FinEBIT}, "ebitda": {Std: banexg.FinEBITDA},
		"basic_eps": {Std: banexg.FinEPSBasic}, "diluted_eps": {Std: banexg.FinEPSDiluted},
	},
	banexg.FinBalance: {
		"total_assets": {Std: banexg.FinTotalAssets}, "total_cur_assets": {Std: banexg.FinCurrentAssets},
		"accounts_receiv": {Std: banexg.FinReceivables}, "inventories": {Std: banexg.FinInventory},
		"fix_assets": {Std: banexg.FinFixedAssets}, "goodwill": {Std: banexg.FinGoodwill}, "intan_assets": {Std: banexg.FinIntangibles},
		"total_liab": {Std: banexg.FinTotalLiabilities}, "total_cur_liab": {Std: banexg.FinCurrentLiab},
		"acct_payable": {Std: banexg.FinPayables}, "st_borr": {Std: banexg.FinShortDebt}, "lt_borr": {Std: banexg.FinLongDebt},
		"total_hldr_eqy_inc_min_int": {Std: banexg.FinTotalEquity}, "total_hldr_eqy_exc_min_int": {Std: banexg.FinEquity},
		"minority_int": {Std: banexg.FinMinorityInterest}, "undistr_porfit": {Std: banexg.FinRetainedEarnings},
	},
	banexg.FinCashflow: {
		"n_cashflow_act": {Std: banexg.FinCashFromOps}, "n_cashflow_inv_act": {Std: banexg.FinCashFromInvesting},
		"n_cash_flows_fnc_act": {Std: banexg.FinCashFromFinancing}, "c_pay_acq_const_fiolta": {Std: banexg.FinCapex, Scale: -1},
		"n_incr_cash_cash_equ": {Std: banexg.FinNetChangeInCash},
	},
	banexg.FinValuation: {
		"total_mv": {Std: banexg.FinMarketCap, Scale: 1e4}, "circ_mv": {Std: banexg.FinFloatMarketCap, Scale: 1e4},
		"total_share": {Std: banexg.FinSharesTotal, Scale: 1e4}, "float_share": {Std: banexg.FinSharesFloat, Scale: 1e4},
		"pe": {Std: banexg.FinPE}, "pe_ttm": {Std: banexg.FinPETTM}, "pb": {Std: banexg.FinPB}, "ps": {Std: banexg.FinPS},
		"ps_ttm": {Std: banexg.FinPSTTM}, "dv_ttm": {Std: banexg.FinDividendYield, Scale: 0.01},
		"turnover_rate": {Std: banexg.FinTurnoverRate, Scale: 0.01},
	},
}
