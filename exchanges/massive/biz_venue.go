package massive

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	corpPageMax     = 5000
	defCalendarDays = 90
	earlyPostEndMin = 17 * 60 // the after-hours session of an early close day ends at 5 PM ET (exchange rule)
	finPageMax      = 1000
)

// finMethods maps a banexg statement to the financials endpoint; ratios have no period and give the latest valuation.
var finMethods = map[string]string{
	banexg.FinIncome:    MethodGetIncome,
	banexg.FinBalance:   MethodGetBalance,
	banexg.FinCashflow:  MethodGetCashflow,
	banexg.FinValuation: MethodGetRatios,
}

// finDicts map Massive's field names to the standard FinReport.Items names, per statement. Massive reports money in
// USD units and ratios as decimals, so nothing is scaled; fields already spelled like the standard (revenue,
// gross_profit, operating_income, ebitda, total_assets, total_liabilities, market_cap, enterprise_value,
// dividend_yield, free_cash_flow ...) need no entry. Only fields whose meaning and sign are unambiguous are mapped:
// capital expenditure, dividends and interest stay under their source names. The valuation ratios are trailing
// figures at the snapshot date.
var finDicts = map[string]map[string]banexg.FinField{
	banexg.FinIncome: {
		"net_income_loss_attributable_common_shareholders": {Std: banexg.FinNetIncome},
		"consolidated_net_income_loss":                     {Std: banexg.FinNetIncomeTotal},
		"basic_earnings_per_share":                         {Std: banexg.FinEPSBasic},
		"diluted_earnings_per_share":                       {Std: banexg.FinEPSDiluted},
		"income_before_income_taxes":                       {Std: banexg.FinPretaxIncome},
		"income_taxes":                                     {Std: banexg.FinIncomeTax},
		"research_development":                             {Std: banexg.FinRDExpense},
		"selling_general_administrative":                   {Std: banexg.FinSGAExpense},
	},
	banexg.FinBalance: {
		"total_current_assets": {Std: banexg.FinCurrentAssets}, "total_current_liabilities": {Std: banexg.FinCurrentLiab},
		"cash_and_equivalents": {Std: banexg.FinCash}, "inventories": {Std: banexg.FinInventory},
		"total_equity_attributable_to_parent": {Std: banexg.FinEquity},
	},
	banexg.FinCashflow: {
		"net_cash_from_operating_activities": {Std: banexg.FinCashFromOps},
		"net_cash_from_investing_activities": {Std: banexg.FinCashFromInvesting},
		"net_cash_from_financing_activities": {Std: banexg.FinCashFromFinancing},
		"change_in_cash_and_equivalents":     {Std: banexg.FinNetChangeInCash},
	},
	banexg.FinValuation: {
		"price_to_earnings": {Std: banexg.FinPETTM}, "price_to_book": {Std: banexg.FinPB}, "price_to_sales": {Std: banexg.FinPSTTM},
		"ev_to_ebitda": {Std: banexg.FinEVToEBITDA}, "return_on_equity": {Std: banexg.FinROE}, "return_on_assets": {Std: banexg.FinROA},
	},
}

// stdItems renames the fields of a record to the standard names. Two source names would otherwise be read as a
// different standard figure and are moved first: the balance sheet's total_equity is the consolidated equity
// (banexg.FinTotalEquity) when the record also has the parent's share, and the ratios' cash is the cash ratio, not
// the cash balance banexg.FinCash names ("cash_ratio").
func stdItems(items map[string]float64, statement string) {
	move := func(from, to string) {
		if v, ok := items[from]; ok {
			delete(items, from)
			items[to] = v
		}
	}
	switch statement {
	case banexg.FinBalance:
		if _, ok := items["total_equity_attributable_to_parent"]; ok {
			move("total_equity", banexg.FinTotalEquity)
		}
	case banexg.FinValuation:
		move("cash", "cash_ratio")
	}
	banexg.StdFinItems(items, finDicts[statement])
}

// finPeriods maps a banexg period to the timeframe of the endpoints and back.
var finPeriods = map[string]string{"annual": "annual", "quarter": "quarterly", "ttm": "trailing_twelve_months"}

// FetchCalendar returns the trading days of an exchange group: market is a symbol of a loaded market or a MIC (XNAS
// is the NASDAQ holiday list, OTCM the OTC one, XNYS/ARCX/XASE/BATS the NYSE one; empty means NYSE; anything else is
// CodeUnsupportMarket). Massive publishes only the upcoming holidays and early closes, so the calendar is known from
// today (New York date) to the last holiday it lists for the exchange: only days in that span are returned
// (FetchCalendarSpan), nothing before today. startMS <= 0 starts today, endMS <= 0 ends defCalendarDays later.
// Sessions follow the documented hours in ET: overnight 9 PM-4 AM (trade dates from 2026-12-07, listed under the
// trade date it settles in; not listed when the evening before is a closed holiday, because Massive does not say
// whether it opens), pre 4:00-9:30, regular 9:30-16:00, post 16:00-20:00; an early close shortens the regular session
// and ends the post session at 17:00.
func (e *Massive) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	byDate, known, err := e.holidays("FetchCalendar", market, params)
	if err != nil {
		return nil, err
	}
	if known.To == "" {
		return nil, nil
	}
	if startMS <= 0 {
		startMS = e.nowMS()
	}
	if endMS <= 0 {
		endMS = startMS + defCalendarDays*24*3600*1000
	}
	want := banexg.DateSpanOf(startMS, endMS, banexg.NYLoc)
	from, to := max(want.From, known.From), min(want.To, known.To)
	var res []*banexg.TradingDay
	closed := func(date string) bool {
		h := byDate[date]
		return h != nil && h.Status == "closed"
	}
	first, _ := time.Parse(time.DateOnly, from)
	for day := first; day.Format(time.DateOnly) <= to; day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		if wd := day.Weekday(); wd != time.Saturday && wd != time.Sunday && !closed(date) {
			res = append(res, tradingDay(date, byDate[date], !closed(day.AddDate(0, 0, -1).Format(time.DateOnly))))
		}
	}
	return banexg.NormCalendar(res, banexg.NYLoc)
}

// FetchCalendarSpan returns the dates Massive knows the holidays of for the exchange group of market: from today
// (New York date) to the last upcoming holiday it lists. Both bounds are empty when it lists none.
func (e *Massive) FetchCalendarSpan(market string, params map[string]interface{}) (*banexg.CalendarSpan, *errs.Error) {
	_, known, err := e.holidays("FetchCalendarSpan", market, params)
	if err != nil {
		return nil, err
	}
	return &known, nil
}

// nowMS is the current time; tests replace clock.
func (e *Massive) nowMS() int64 {
	if e.clock != nil {
		return e.clock()
	}
	return e.MilliSeconds()
}

// holidays loads the upcoming holidays of the exchange group of a calendar market by date, and the span they cover.
func (e *Massive) holidays(caller, market string, params map[string]interface{}) (map[string]*Holiday, banexg.CalendarSpan, *errs.Error) {
	var known banexg.CalendarSpan
	mic := strings.ToUpper(market)
	if m, ok := e.GetMarketBy(market); ok {
		mic = m.ExgReal
	} else if strings.Contains(market, ".") { // a symbol: only a loaded market tells its exchange
		m, err := e.GetMarket(market)
		if err != nil {
			return nil, known, err
		}
		mic = m.ExgReal
	}
	exg, ok := holidayExgs[mic]
	if !ok {
		return nil, known, errs.NewMsg(errs.CodeUnsupportMarket, "massive calendar does not know market %q", market)
	}
	content, err := e.CallApi(caller, MethodGetHolidays, banexg.AccParams(params))
	if err != nil {
		return nil, known, err
	}
	var holidays []Holiday
	if err = utils.UnmarshalTo([]byte(content), &holidays); err != nil {
		return nil, known, err
	}
	today := banexg.DateStr(e.nowMS(), banexg.NYLoc)
	byDate := make(map[string]*Holiday)
	for i, h := range holidays {
		if h.Exchange != exg {
			continue
		}
		byDate[h.Date] = &holidays[i]
		if h.Date >= today && h.Date > known.To {
			known.From, known.To = today, h.Date
		}
	}
	return byDate, known, nil
}

// usSessions is the documented US day in ET (the template of Market.Sessions and of the calendar): overnight from
// 9 PM of the evening before (Sunday to Thursday evenings; the calendar only lists it from trade date overnightFrom),
// pre-market, regular and after-hours.
var usSessions = []banexg.SessionSpec{
	{Kind: banexg.SessionNight, Days: 1<<time.Sunday | 1<<time.Monday | 1<<time.Tuesday | 1<<time.Wednesday | 1<<time.Thursday,
		Start: overnightMin, End: 24*60 + banexg.USPreStartMin},
	{Kind: banexg.SessionPre, Start: banexg.USPreStartMin, End: banexg.USOpenMin},
	{Kind: banexg.SessionRegular, Start: banexg.USOpenMin, End: banexg.USCloseMin},
	{Kind: banexg.SessionPost, Start: banexg.USCloseMin, End: banexg.USPostEndMin},
}

var usDay = &banexg.Market{TimeZone: banexg.TZNewYork, Sessions: usSessions}

// tradingDay expands usSessions to a trade date; the overnight session is the one that began on the evening before
// (left out when night is false). An early close day takes its open and close from the holiday record and ends the
// after-hours session at 5 PM.
func tradingDay(date string, h *Holiday, night bool) *banexg.TradingDay {
	d := &banexg.TradingDay{Date: date}
	var open, closeMS int64
	if h != nil && h.Status == "early-close" {
		if closeMS = utils.ParseTimeMs(h.Close); closeMS > 0 {
			d.HalfDay = true
		}
		open = utils.ParseTimeMs(h.Open)
	}
	if night && date >= overnightFrom {
		prev := banexg.DateStr(banexg.DateMS(date, banexg.NYLoc)-12*3600*1000, banexg.NYLoc)
		for _, s := range usDay.SessionsOn(prev) {
			if s.Kind == banexg.SessionNight {
				d.Sessions = append(d.Sessions, s)
			}
		}
	}
	for _, s := range usDay.SessionsOn(date) {
		switch s.Kind {
		case banexg.SessionNight:
			continue // begins the evening before the next trade date
		case banexg.SessionPre:
			s.End = cmp.Or(open, s.End)
		case banexg.SessionRegular:
			s.Start, s.End = cmp.Or(open, s.Start), cmp.Or(closeMS, s.End)
		case banexg.SessionPost:
			s.Start = cmp.Or(closeMS, s.Start)
			if closeMS > 0 {
				s.End = banexg.ClockMS(date, banexg.NYLoc, earlyPostEndMin)
			}
		}
		d.Sessions = append(d.Sessions, s)
	}
	return d
}

// FetchCorpActions returns splits (reverse splits and stock dividends included; Ratio = split_to / split_from) and
// cash dividends (Cash = cash_amount per share on the share basis of the ex-date) with ex-date in [since, until]
// ascending, from the non-deprecated /stocks/v1/splits and /stocks/v1/dividends endpoints.
func (e *Massive) FetchCorpActions(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.CorpAction, *errs.Error) {
	id := idOf(symbol)
	query := func(field string) map[string]interface{} {
		q := banexg.AccParams(params, "ticker", id, "sort", field+".asc", "limit", corpPageMax)
		if since > 0 {
			q[field+".gte"] = banexg.DateStr(since, banexg.NYLoc)
		}
		if until > 0 {
			q[field+".lte"] = banexg.DateStr(until, banexg.NYLoc)
		}
		return q
	}
	splits, sInfos, err := fetchRows[Split](e, "FetchCorpActions", MethodGetSplits, query("execution_date"), 0)
	if err != nil {
		return nil, err
	}
	divs, dInfos, err := fetchRows[Dividend](e, "FetchCorpActions", MethodGetDividends, query("ex_dividend_date"), 0)
	if err != nil {
		return nil, err
	}
	var res []*banexg.CorpAction
	for i, s := range splits {
		if s.SplitFrom > 0 && s.SplitTo > 0 {
			res = append(res, &banexg.CorpAction{Symbol: symbolOf(id), Type: banexg.CorpSplit, ExTime: banexg.DateMS(s.ExecutionDate, banexg.NYLoc),
				Ratio: float64(s.SplitTo / s.SplitFrom), Currency: usdCode, Info: sInfos[i]})
		}
	}
	for i, d := range divs {
		cur := strings.ToUpper(d.Currency)
		if cur == "" {
			cur = usdCode
		}
		res = append(res, &banexg.CorpAction{Symbol: symbolOf(id), Type: banexg.CorpDividend, ExTime: banexg.DateMS(d.ExDividendDate, banexg.NYLoc),
			PayTime: banexg.DateMS(d.PayDate, banexg.NYLoc), Cash: float64(d.CashAmount), Currency: cur, Info: dInfos[i]})
	}
	res = slices.DeleteFunc(res, func(a *banexg.CorpAction) bool { return a.ExTime <= 0 })
	sort.SliceStable(res, func(i, j int) bool { return res[i].ExTime < res[j].ExTime })
	return res, nil
}

// FetchFinReports returns the statements (FinIncome, FinBalance, FinCashflow) of a company by period end ascending
// (period "annual", "quarter" or "ttm"; balance sheets have no ttm), or its latest valuation ratios (FinValuation,
// no period, since and limit). Items holds the numeric fields of the record under Massive's names, in USD as reported
// (the endpoints carry no currency); PubTime is the filing date of the latest SEC filing that included the period, so
// restated periods carry the restatement date. These endpoints need the Advanced plan or the Financials & Ratios expansion.
func (e *Massive) FetchFinReports(symbol, statement, period string, since int64, limit int, params map[string]interface{}) ([]*banexg.FinReport, *errs.Error) {
	method, ok := finMethods[statement]
	if !ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "unknown statement %q", statement)
	}
	id := idOf(symbol)
	args := banexg.AccParams(params, "tickers", id, "limit", finPageMax)
	latest := false
	if statement == banexg.FinValuation {
		delete(args, "tickers")
		args["ticker"] = id
	} else {
		tf, ok := finPeriods[period]
		if tf == "trailing_twelve_months" && statement == banexg.FinBalance {
			return nil, errs.NewMsg(errs.CodeNotSupport, "balance sheets are point-in-time: there is no ttm")
		}
		if !ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid period %q for %s", period, statement)
		}
		args["timeframe"], args["sort"] = tf, "period_end.asc"
		if since > 0 {
			args["period_end.gte"] = banexg.DateStr(since, banexg.NYLoc)
		} else if limit > 0 { // newest limit periods: page backwards from the end
			args["sort"], latest = "period_end.desc", true
		}
	}
	rows, infos, err := fetchRows[Financial](e, "FetchFinReports", method, args, limit)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.FinReport, len(rows))
	for i, r := range rows {
		items := numItems(infos[i])
		delete(items, "fiscal_year")
		delete(items, "fiscal_quarter")
		stdItems(items, statement)
		end, pub, per := banexg.DateMS(r.PeriodEnd, banexg.NYLoc), banexg.DateMS(r.FilingDate, banexg.NYLoc), period
		if statement == banexg.FinValuation {
			end, pub, per = banexg.DateMS(r.Date, banexg.NYLoc), banexg.DateMS(r.Date, banexg.NYLoc), ""
		}
		res[i] = &banexg.FinReport{Symbol: symbolOf(id), Statement: statement, Period: per, EndTime: end, PubTime: pub,
			Currency: usdCode, Items: items, Info: infos[i]}
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	if latest {
		slices.Reverse(res)
	}
	return res, nil
}
