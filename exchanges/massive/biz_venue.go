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

// finPeriods maps a banexg period to the timeframe of the endpoints and back.
var finPeriods = map[string]string{"annual": "annual", "quarter": "quarterly", "ttm": "trailing_twelve_months"}

// FetchCalendar returns the trading days of an exchange group: market is a symbol or a MIC (XNAS is the NASDAQ
// holiday calendar, OTCM the OTC one, anything else the NYSE one; empty means NYSE). Massive publishes only the
// upcoming holidays and early closes, so days before today are listed as plain weekdays. Sessions follow the
// documented hours in ET: overnight 9 PM-4 AM (trade dates from 2026-12-07), pre 4:00-9:30, regular 9:30-16:00,
// post 16:00-20:00; an early close shortens the regular session and ends the post session at 17:00.
func (e *Massive) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	mic := strings.ToUpper(market)
	if m, ok := e.GetMarketBy(market); ok {
		mic = m.ExgReal
	}
	exg, ok := holidayExgs[mic]
	if !ok {
		exg = defHolidayExg
	}
	content, err := e.CallApi("FetchCalendar", MethodGetHolidays, banexg.AccParams(params))
	if err != nil {
		return nil, err
	}
	var holidays []Holiday
	if err = utils.UnmarshalTo([]byte(content), &holidays); err != nil {
		return nil, err
	}
	byDate := make(map[string]*Holiday)
	for i, h := range holidays {
		if h.Exchange == exg {
			byDate[h.Date] = &holidays[i]
		}
	}
	if startMS <= 0 {
		startMS = e.MilliSeconds()
	}
	if endMS <= 0 {
		endMS = startMS + defCalendarDays*24*3600*1000
	}
	var res []*banexg.TradingDay
	for day := time.UnixMilli(banexg.DateMS(banexg.DateStr(startMS, banexg.NYLoc), banexg.NYLoc)).In(banexg.NYLoc); day.UnixMilli() <= endMS; day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		h := byDate[date]
		if wd := day.Weekday(); wd != time.Saturday && wd != time.Sunday && (h == nil || h.Status != "closed") {
			res = append(res, tradingDay(date, h))
		}
	}
	return res, nil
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

// tradingDay expands usSessions to a trade date; the overnight session is the one that began on the evening before.
// An early close day takes its open and close from the holiday record and ends the after-hours session at 5 PM.
func tradingDay(date string, h *Holiday) *banexg.TradingDay {
	d := &banexg.TradingDay{Date: date}
	var open, closeMS int64
	if h != nil && h.Status == "early-close" {
		if closeMS = utils.ParseTimeMs(h.Close); closeMS > 0 {
			d.HalfDay = true
		}
		open = utils.ParseTimeMs(h.Open)
	}
	if date >= overnightFrom {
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
