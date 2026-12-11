package eodhd

import (
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	holidayOfficial = "Official" // the exchange is closed; "Bank" holidays leave it open
	holidayEarly    = "EarlyClose"
	filterValuation = "General::CurrencyCode,Highlights,Valuation"
)

var weekdays = map[string]time.Weekday{"Sun": 0, "Mon": 1, "Tue": 2, "Wed": 3, "Thu": 4, "Fri": 5, "Sat": 6}

// finSections and finPeriods map banexg statements and periods to the Financials sections and period keys.
var finSections = map[string]string{banexg.FinIncome: "Income_Statement", banexg.FinBalance: "Balance_Sheet", banexg.FinCashflow: "Cash_Flow"}
var finPeriods = map[string]string{"annual": "yearly", "quarter": "quarterly"}

// exchangeCodeOf resolves a symbol, a MIC, an EODHD exchange code or a symbol suffix to the EODHD exchange code. A
// value it does not know is taken as an EODHD exchange code outside the adapter's table (upper-cased): EODHD answers
// 404 for a code it does not have.
func (e *EODHD) exchangeCodeOf(market string) string {
	if m, ok := e.GetMarketBy(market); ok {
		market = m.ID
	}
	if strings.Contains(market, ".") {
		_, suffix := splitSymbol(market)
		market = suffix
	}
	market = strings.ToUpper(market)
	for _, tbl := range []map[string]*exchange{byCode, bySuffix} {
		if ex, ok := tbl[market]; ok {
			return ex.code
		}
	}
	if m := banexg.MicOf(market); m != nil && bySuffix[m.Suffix] != nil {
		return bySuffix[m.Suffix].code
	}
	return market
}

// FetchCalendar returns the trading days of an exchange (market is a symbol, an EODHD exchange code, a symbol
// suffix or a MIC; anything else is sent as an EODHD exchange code and fails with CodeDataNotFound when EODHD has none). The sessions come from the exchange details (pre-market,
// regular split at the lunch break, after-hours; local times of the exchange zone; a session that runs past
// midnight is cut there). "Official" holidays are closed days, "EarlyClose" days end the regular session at the
// given time and drop the after-hours one, "Bank" holidays leave the exchange open. EODHD publishes holidays for a
// limited window around today: only the days between the first and the last holiday it lists are returned
// (FetchCalendarSpan), nothing is answered as a plain working day outside it. startMS <= 0 starts at the first
// known day, endMS <= 0 ends at the last.
func (e *EODHD) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	d, loc, known, err := e.calendarDetails("FetchCalendar", market)
	if err != nil {
		return nil, err
	}
	if known.From == "" {
		return nil, nil
	}
	working := make(map[time.Weekday]bool)
	for _, name := range strings.Split(d.TradingHours.WorkingDays, ",") {
		if wd, ok := weekdays[strings.TrimSpace(name)]; ok {
			working[wd] = true
		}
	}
	if len(working) == 0 {
		for wd := time.Monday; wd <= time.Friday; wd++ {
			working[wd] = true
		}
	}
	want := banexg.DateSpanOf(startMS, endMS, loc)
	from, to := max(want.From, known.From), known.To
	if want.To != "" {
		to = min(to, want.To)
	}
	var res []*banexg.TradingDay
	first, _ := time.Parse(time.DateOnly, from)
	for day := first; day.Format(time.DateOnly) <= to; day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		h := d.ExchangeHolidays[date]
		if working[day.Weekday()] && h.Type != holidayOfficial {
			res = append(res, d.tradingDay(date, h.Type == holidayEarly, h.EarlyClose, loc))
		}
	}
	res, err = banexg.NormCalendar(res, loc)
	if err != nil {
		return nil, err
	}
	// a piece cut at midnight may fall on a closed day or outside the answer: such days are not trading days
	return banexg.CalendarSpan{From: from, To: to}.Clip(slices.DeleteFunc(res, func(t *banexg.TradingDay) bool {
		return d.ExchangeHolidays[t.Date].Type == holidayOfficial
	})), nil
}

// FetchCalendarSpan returns the dates whose holidays EODHD has published for the exchange of market: from the first
// to the last holiday of the exchange details (the list is complete in between). Both bounds are empty when no
// holiday is listed, and FetchCalendar then returns nothing.
func (e *EODHD) FetchCalendarSpan(market string, params map[string]interface{}) (*banexg.CalendarSpan, *errs.Error) {
	_, _, known, err := e.calendarDetails("FetchCalendarSpan", market)
	if err != nil {
		return nil, err
	}
	return &known, nil
}

// calendarDetails loads the exchange details of a calendar market with its zone and the span of listed holidays.
func (e *EODHD) calendarDetails(caller, market string) (*exchangeDetails, *time.Location, banexg.CalendarSpan, *errs.Error) {
	var known banexg.CalendarSpan
	code := e.exchangeCodeOf(market)
	if code == "" {
		return nil, nil, known, errs.NewMsg(errs.CodeUnsupportMarket, "eodhd calendar needs a symbol, an exchange code or a MIC")
	}
	d, err := e.fetchDetails(caller, code)
	if err != nil {
		return nil, nil, known, err
	}
	loc, err_ := time.LoadLocation(d.Timezone)
	if err_ != nil {
		return nil, nil, known, errs.NewMsg(errs.CodeInvalidResponse, "invalid timezone %q of exchange %s", d.Timezone, d.Code)
	}
	for date := range d.ExchangeHolidays {
		if _, err_ := time.Parse(time.DateOnly, date); err_ != nil {
			continue
		}
		if known.From == "" || date < known.From {
			known.From = date
		}
		if date > known.To {
			known.To = date
		}
	}
	return d, loc, known, nil
}

// tradingDay expands the session template to a date. On an early close day (close is the early close time) the
// sessions end at close and the after-hours session is dropped.
func (d *exchangeDetails) tradingDay(date string, early bool, close string, loc *time.Location) *banexg.TradingDay {
	day := &banexg.TradingDay{Date: date, HalfDay: early}
	end := int64(1<<62 - 1)
	if cl, ok := clockMS(close); early && ok {
		end = banexg.ClockMS(date, loc, int(cl/60000))
	}
	tpl := &banexg.Market{TimeZone: loc.String(), Sessions: d.sessionSpecs()}
	for _, s := range tpl.SessionsOn(date) {
		if s.Kind == banexg.SessionPost && early {
			continue
		}
		if s.End = min(s.End, end); s.Start < s.End {
			day.Sessions = append(day.Sessions, s)
		}
	}
	return day
}

// FetchCorpActions returns cash dividends (Cash = the unadjusted amount per share of the ex-date, Currency as
// reported) and splits (Ratio = new/old shares, so 4:1 is 4 and a reverse 1:10 is 0.1) with ex-date in [since, until].
func (e *EODHD) FetchCorpActions(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.CorpAction, *errs.Error) {
	id, loc := idOf(symbol), locOf(symbol)
	var rng []interface{}
	if since > 0 {
		rng = append(rng, "from", banexg.DateStr(since, loc))
	}
	if until > 0 {
		rng = append(rng, "to", banexg.DateStr(until, loc))
	}
	content, err := e.get("FetchCorpActions", MethodDividends, id, params, rng...)
	if err != nil {
		return nil, err
	}
	divs, dInfos, err := utils.DecodeList[dividend](json.RawMessage(content))
	if err != nil {
		return nil, err
	}
	if content, err = e.get("FetchCorpActions", MethodSplits, id, params, rng...); err != nil {
		return nil, err
	}
	splits, sInfos, err := utils.DecodeList[split](json.RawMessage(content))
	if err != nil {
		return nil, err
	}
	sym := symbolOf(id)
	var res []*banexg.CorpAction
	for i, d := range divs {
		cash := d.UnadjustedValue
		if cash <= 0 {
			cash = d.Value
		}
		if ex := banexg.DateMS(d.Date, loc); ex > 0 && cash > 0 {
			res = append(res, &banexg.CorpAction{Symbol: sym, Type: banexg.CorpDividend, ExTime: ex, PayTime: banexg.DateMS(d.PaymentDate, loc),
				Cash: float64(cash), Currency: d.Currency, Info: dInfos[i]})
		}
	}
	for i, s := range splits {
		newSh, oldSh, _ := strings.Cut(s.Split, "/")
		ratio, old := 0.0, utils.StrToFloat(oldSh)
		if old > 0 { // a malformed split string must not become an infinite ratio
			ratio = utils.StrToFloat(newSh) / old
		}
		if ex := banexg.DateMS(s.Date, loc); ex > 0 && ratio > 0 && ratio != 1 {
			res = append(res, &banexg.CorpAction{Symbol: sym, Type: banexg.CorpSplit, ExTime: ex, Ratio: ratio, Info: sInfos[i]})
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].ExTime < res[j].ExTime })
	return res, nil
}

// FetchAdjFactors derives the cumulative backward factors (post-adjusted price = raw * Factor, 1 at the first bar
// of the history) at each ex-date of dividends and splits from EODHD's adjusted_close/close of the first daily bar
// on or after it. adjusted_close has 4 decimals, so factors of very low priced early history carry that rounding.
func (e *EODHD) FetchAdjFactors(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.AdjFactor, *errs.Error) {
	loc := locOf(symbol)
	bars, err := e.eodFetch("FetchAdjFactors", idOf(symbol), "d", firstDate, "", params)
	if err != nil || len(bars) == 0 {
		return nil, err
	}
	actions, err := e.FetchCorpActions(symbol, since, until, params)
	if err != nil {
		return nil, err
	}
	ratio := func(b *eodBar) float64 {
		if b.Close <= 0 || b.AdjustedClose <= 0 {
			return 1
		}
		return float64(b.AdjustedClose / b.Close)
	}
	first := ratio(bars[0])
	var res []*banexg.AdjFactor
	for _, a := range actions {
		i := sort.Search(len(bars), func(i int) bool { return banexg.DateMS(bars[i].Date, loc) >= a.ExTime })
		if i == len(bars) || i == 0 {
			continue
		}
		f := &banexg.AdjFactor{Time: a.ExTime, Factor: ratio(bars[i]) / first}
		if n := len(res); n > 0 && res[n-1].Time == f.Time {
			res[n-1] = f
		} else {
			res = append(res, f)
		}
	}
	return res, nil
}

// FetchFinReports returns the statements (FinIncome, FinBalance, FinCashflow; period "annual", "quarter" or "ttm" (income and cashflow only, summed from
// four single-quarter reports by banexg.TTMReports)) of
// a company by period end ascending: the newest `limit` periods, or the first `limit` from since. Items holds the
// figures finDicts knows under the standard banexg.Fin* names and every other numeric field lower-cased; PubTime is the filing date (0 when EODHD has none). FinValuation is the current
// snapshot of the Highlights and Valuation sections (period, since and limit are ignored; EndTime and PubTime
// are now). Each request costs 10 API calls; funds and indexes have no such data and give an empty list.
func (e *EODHD) FetchFinReports(symbol, statement, period string, since int64, limit int, params map[string]interface{}) ([]*banexg.FinReport, *errs.Error) {
	id, loc := idOf(symbol), locOf(symbol)
	filter, cur := filterValuation, ""
	if statement != banexg.FinValuation {
		section, ok := finSections[statement]
		per, ok2 := finPeriods[period]
		if period == "ttm" {
			if statement == banexg.FinBalance {
				return nil, errs.NewMsg(errs.CodeNotSupport, "balance sheets are point-in-time: there is no ttm")
			}
			per, ok2 = finPeriods["quarter"], true
		}
		if !ok || !ok2 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid statement %q or period %q", statement, period)
		}
		filter = "Financials::" + section + "::" + per
	}
	content, err := e.get("FetchFinReports", MethodFundamentals, id, params, "filter", filter)
	if err != nil {
		return nil, err
	}
	var recs map[string]interface{}
	if json.Unmarshal([]byte(content), &recs) != nil { // "NA" or [] for symbols without fundamentals
		return nil, nil
	}
	now := e.MilliSeconds()
	if statement == banexg.FinValuation {
		cur, _ = recs["General::CurrencyCode"].(string)
		items, info := map[string]float64{}, map[string]interface{}{}
		for _, sec := range []string{"Highlights", "Valuation"} {
			if m, ok := recs[sec].(map[string]interface{}); ok {
				info[sec] = m
				mergeItems(items, m)
			}
		}
		banexg.StdFinItems(items, finDicts[statement])
		if len(items) == 0 {
			return nil, nil
		}
		return []*banexg.FinReport{{Symbol: symbolOf(id), Statement: statement, EndTime: now, PubTime: now, Currency: cur, Items: items, Info: banexg.InfoOf(info)}}, nil
	}
	var res []*banexg.FinReport
	for date, v := range recs {
		m, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		items := map[string]float64{}
		mergeItems(items, m)
		banexg.StdFinItems(items, finDicts[statement])
		cur, _ := m["currency_symbol"].(string)
		filing, _ := m["filing_date"].(string)
		res = append(res, &banexg.FinReport{Symbol: symbolOf(id), Statement: statement, Period: period, EndTime: banexg.DateMS(date, loc),
			PubTime: banexg.DateMS(filing, loc), Currency: cur, Items: items, Info: banexg.InfoOf(m)})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].EndTime < res[j].EndTime })
	if period == "ttm" { // the quarterly figures are single-quarter (four of them add up to the annual report)
		res = banexg.TTMReports(res, false)
	}
	if since > 0 {
		res = res[sort.Search(len(res), func(i int) bool { return res[i].EndTime >= since }):]
	}
	return utils.Clip(res, since <= 0, limit), nil
}

// finDicts map EODHD's lower-cased field names to the standard FinReport.Items names, per statement. EODHD reports
// money in units of the record's currency and ratios as decimals, so nothing is scaled. Only fields whose meaning
// and sign are unambiguous are mapped: capitalExpenditures, dividendsPaid, interestExpense and
// totalOperatingExpenses stay under their source names (their sign or scope is not documented), as does
// Highlights.PERatio (the same trailing figure as Valuation.TrailingPE).
var finDicts = map[string]map[string]banexg.FinField{
	banexg.FinIncome: {
		"totalrevenue": {Std: banexg.FinRevenue}, "costofrevenue": {Std: banexg.FinCostOfRevenue},
		"grossprofit": {Std: banexg.FinGrossProfit}, "researchdevelopment": {Std: banexg.FinRDExpense},
		"sellinggeneraladministrative": {Std: banexg.FinSGAExpense}, "operatingincome": {Std: banexg.FinOperatingIncome},
		"incomebeforetax": {Std: banexg.FinPretaxIncome}, "incometaxexpense": {Std: banexg.FinIncomeTax},
		"netincome": {Std: banexg.FinNetIncome}, "ebit": {Std: banexg.FinEBIT}, "ebitda": {Std: banexg.FinEBITDA},
	},
	banexg.FinBalance: {
		"totalassets": {Std: banexg.FinTotalAssets}, "totalcurrentassets": {Std: banexg.FinCurrentAssets},
		"cashandequivalents": {Std: banexg.FinCash}, "inventory": {Std: banexg.FinInventory},
		"goodwill": {Std: banexg.FinGoodwill}, "totalliab": {Std: banexg.FinTotalLiabilities},
		"totalcurrentliabilities": {Std: banexg.FinCurrentLiab}, "accountspayable": {Std: banexg.FinPayables},
		"shorttermdebt": {Std: banexg.FinShortDebt}, "longtermdebt": {Std: banexg.FinLongDebt},
		"totalstockholderequity": {Std: banexg.FinEquity}, "retainedearnings": {Std: banexg.FinRetainedEarnings},
	},
	banexg.FinCashflow: {
		"totalcashfromoperatingactivities":      {Std: banexg.FinCashFromOps},
		"totalcashflowsfrominvestingactivities": {Std: banexg.FinCashFromInvesting},
		"totalcashfromfinancingactivities":      {Std: banexg.FinCashFromFinancing},
		"freecashflow":                          {Std: banexg.FinFreeCashFlow},
		"changeincash":                          {Std: banexg.FinNetChangeInCash},
	},
	banexg.FinValuation: {
		"marketcapitalization": {Std: banexg.FinMarketCap}, "trailingpe": {Std: banexg.FinPETTM},
		"forwardpe": {Std: banexg.FinPEForward}, "pricesalesttm": {Std: banexg.FinPSTTM}, "pricebookmrq": {Std: banexg.FinPB},
		"dividendyield": {Std: banexg.FinDividendYield}, "enterprisevalue": {Std: banexg.FinEnterpriseVal},
		"enterprisevalueebitda": {Std: banexg.FinEVToEBITDA}, "returnonequityttm": {Std: banexg.FinROE},
		"returnonassetsttm": {Std: banexg.FinROA}, "ebitda": {Std: banexg.FinEBITDA},
	},
}

// mergeItems adds the numeric fields of a record (numbers or numeric strings) under lower-cased names.
func mergeItems(items map[string]float64, rec map[string]interface{}) {
	for k, v := range rec {
		switch x := v.(type) {
		case float64:
			items[strings.ToLower(k)] = x
		case string:
			if f, err := strconv.ParseFloat(x, 64); err == nil {
				items[strings.ToLower(k)] = f
			}
		}
	}
}
