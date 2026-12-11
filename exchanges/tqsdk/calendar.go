package tqsdk

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// holidayCal is Tianqin's list of weekdays on which the China exchanges are closed
// (files.shinnytech.com/shinny_chinese_holiday.json); it covers whole calendar years.
type holidayCal struct {
	off         map[string]bool
	first, last int // first and last covered year
}

func (e *TqSdk) loadHolidays() (*holidayCal, *errs.Error) {
	e.listLock.Lock()
	defer e.listLock.Unlock()
	if e.holidays.off != nil {
		return &e.holidays, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	body, err := e.CallApi("loadHolidays", MethodHolidays, map[string]interface{}{banexg.ParamContext: ctx})
	if err != nil {
		return nil, err
	}
	cal, err := parseHolidays([]byte(body))
	if err != nil {
		return nil, err
	}
	e.holidays = *cal
	return cal, nil
}

func parseHolidays(raw []byte) (*holidayCal, *errs.Error) {
	var days []string
	if err := json.Unmarshal(raw, &days); err != nil || len(days) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "invalid holiday list")
	}
	cal := &holidayCal{off: make(map[string]bool, len(days))}
	for _, d := range days {
		cal.off[d] = true
	}
	first, err1 := time.Parse(time.DateOnly, days[0])
	last, err2 := time.Parse(time.DateOnly, days[len(days)-1])
	if err1 != nil || err2 != nil {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "invalid holiday dates")
	}
	cal.first, cal.last = first.Year(), last.Year()
	return cal, nil
}

func (c *holidayCal) trading(d time.Time) bool {
	return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday && !c.off[d.Format(time.DateOnly)]
}

func (c *holidayCal) prevTrading(d time.Time) time.Time {
	for i := 0; i < 20; i++ {
		d = d.AddDate(0, 0, -1)
		if c.trading(d) {
			return d
		}
	}
	return d
}

// span is the dates the holiday list covers: its whole first to last year.
func (c *holidayCal) span() banexg.CalendarSpan {
	return banexg.CalendarSpan{From: time.Date(c.first, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly),
		To: time.Date(c.last, 12, 31, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)}
}

// calendarMarket resolves the market argument of the calendar methods: nil for an exchange code or MIC of a China
// futures exchange (the days are the same for all of them), else the market of the symbol; anything else fails.
func (e *TqSdk) calendarMarket(market string) (*banexg.Market, *errs.Error) {
	if _, isExchange := exchangeCode(market); isExchange {
		return nil, nil
	}
	if market == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "calendar: a symbol or an exchange (SHFE, XSGE ...) is required")
	}
	ms, err := e.symbolMarkets([]string{market})
	if err != nil {
		return nil, err
	}
	return ms[0], nil
}

// FetchCalendarSpan returns the dates FetchCalendar can answer: the years of the published holiday list.
func (e *TqSdk) FetchCalendarSpan(market string, params map[string]interface{}) (*banexg.CalendarSpan, *errs.Error) {
	if _, err := e.calendarMarket(market); err != nil {
		return nil, err
	}
	cal, err := e.loadHolidays()
	if err != nil {
		return nil, err
	}
	span := cal.span()
	return &span, nil
}

// FetchCalendar lists the trading days (China time dates) from the date of startMS to the date of endMS, both
// included. market is a symbol, whose sessions are filled in (the night session is listed under the trading day it
// settles in, and is left out when the exchange does not open it: on the eve of a holiday), or an exchange code or
// MIC (SHFE, XSGE ...), which yields the dates without sessions. The list is the exchange holiday calendar: only
// dates inside FetchCalendarSpan are returned, a request beyond it is cut there. startMS <= 0 starts at the first
// covered date, endMS <= 0 ends at the last.
func (e *TqSdk) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	mk, err := e.calendarMarket(market)
	if err != nil {
		return nil, err
	}
	cal, err := e.loadHolidays()
	if err != nil {
		return nil, err
	}
	known, want := cal.span(), banexg.DateSpanOf(startMS, endMS, cst)
	from, to := max(known.From, want.From), known.To
	if want.To != "" {
		to = min(to, want.To)
	}
	start, _ := time.Parse(time.DateOnly, from)
	end, _ := time.Parse(time.DateOnly, to)
	var dates []string
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if cal.trading(d) {
			dates = append(dates, d.Format(time.DateOnly))
		}
	}
	if len(dates) == 0 {
		return nil, nil
	}
	if mk == nil || len(mk.Sessions) == 0 {
		res := make([]*banexg.TradingDay, len(dates))
		for i, date := range dates {
			res[i] = &banexg.TradingDay{Date: date}
		}
		return res, nil
	}
	first, _ := time.Parse(time.DateOnly, dates[0])
	prev := cal.prevTrading(first).Format(time.DateOnly)
	if !known.Contains(prev) { // the holidays before the covered years are unknown: no night session for that day
		prev = ""
	}
	return banexg.NormCalendar(banexg.ExpandSessions(mk.Sessions, cst, dates, prev, false), cst)
}

// exchangeCode returns the china futures exchange code of a code or MIC.
func exchangeCode(s string) (string, bool) {
	if x := banexg.FutureExchangeOf(strings.ToUpper(s)); x.TimeZone == "Asia/Shanghai" {
		return x.Code, true
	}
	return "", false
}
