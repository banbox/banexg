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

// FetchCalendar lists the trading days (China time dates) between startMS and endMS. market is a symbol, whose
// sessions are filled in (the night session is listed under the trading day it belongs to), or an exchange
// code (SHFE, XSGE ...), which yields the days only. The list is the exchange holiday calendar: days beyond
// the year of the last published holiday are rejected.
func (e *TqSdk) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	cal, err := e.loadHolidays()
	if err != nil {
		return nil, err
	}
	var mk *banexg.Market
	if _, isExchange := exchangeCode(market); !isExchange {
		ms, err := e.symbolMarkets([]string{market})
		if err != nil {
			return nil, err
		}
		mk = ms[0]
	}
	start, end := time.UnixMilli(startMS).In(cst), time.UnixMilli(endMS).In(cst)
	if start.Year() < cal.first || end.Year() > cal.last {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "holiday calendar covers %d-%d", cal.first, cal.last)
	}
	var res []*banexg.TradingDay
	for d := civil(start); !d.After(civil(end)); d = d.AddDate(0, 0, 1) {
		if !cal.trading(d) {
			continue
		}
		day := &banexg.TradingDay{Date: d.Format(time.DateOnly)}
		if mk != nil {
			day.Sessions = sessionsOf(mk, d, cal.prevTrading(d))
		}
		res = append(res, day)
	}
	return res, nil
}

// civil is the UTC midnight of the China date of t, a plain date to step through.
func civil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// exchangeCode returns the china futures exchange code of a code or MIC.
func exchangeCode(s string) (string, bool) {
	if x := banexg.FutureExchangeOf(strings.ToUpper(s)); x.TimeZone == "Asia/Shanghai" {
		return x.Code, true
	}
	return "", false
}

// sessionsOf places the day sessions on the trading day and the night sessions on the previous trading day.
func sessionsOf(m *banexg.Market, day, prev time.Time) []*banexg.TradingSession {
	var res []*banexg.TradingSession
	add := func(kind string, date time.Time) {
		for _, s := range m.SessionsOn(date.Format(time.DateOnly)) {
			if s.Kind == kind {
				res = append(res, s)
			}
		}
	}
	add(banexg.SessionNight, prev)
	add(banexg.SessionRegular, day)
	return res
}
