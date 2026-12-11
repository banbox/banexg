package ctrader

import (
	"slices"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// weekOffset returns the wall clock time `sec` seconds after Sunday 00:00 of the week starting at wk (DST safe).
func weekOffset(wk time.Time, sec int64) time.Time {
	return time.Date(wk.Year(), wk.Month(), wk.Day()+int(sec/86400), int(sec%86400/3600), int(sec%3600/60), int(sec%60), 0, wk.Location())
}

// subtract removes [cutStart, cutEnd) from the sessions.
func subtract(rows []*banexg.TradingSession, cutStart, cutEnd int64) []*banexg.TradingSession {
	var res []*banexg.TradingSession
	for _, r := range rows {
		if cutEnd <= r.Start || cutStart >= r.End {
			res = append(res, r)
			continue
		}
		if cutStart > r.Start {
			res = append(res, &banexg.TradingSession{Kind: r.Kind, Start: r.Start, End: cutStart})
		}
		if cutEnd < r.End {
			res = append(res, &banexg.TradingSession{Kind: r.Kind, Start: cutEnd, End: r.End})
		}
	}
	return res
}

// scheduleSessions converts the weekly schedule of a symbol (intervals in seconds from Sunday 00:00 of the schedule
// time zone) to Market.Sessions: one template per start weekday, minutes rounded to the nearest, End > 1440 when
// crossing midnight. Intervals with the same minutes on several days share one template.
func scheduleSessions(sym *Symbol) []banexg.SessionSpec {
	var res []banexg.SessionSpec
	for _, iv := range sym.Schedule {
		day := iv.StartSecond / 86400
		start, end := int((iv.StartSecond-day*86400+30)/60), int((iv.EndSecond-day*86400+30)/60)
		bit := uint8(1) << (day % 7)
		if i := slices.IndexFunc(res, func(s banexg.SessionSpec) bool { return s.Start == start && s.End == end }); i >= 0 {
			res[i].Days |= bit
		} else {
			res = append(res, banexg.SessionSpec{Kind: banexg.SessionRegular, Days: bit, Start: start, End: end})
		}
	}
	return res
}

// tradingSessions expands Market.Sessions over [startMS, endMS) and removes the broker holidays.
func tradingSessions(m *banexg.Market, sym *Symbol, startMS, endMS int64) ([]*banexg.TradingSession, *time.Location, *errs.Error) {
	loc, err := time.LoadLocation(sym.ScheduleTimeZone) // "" is UTC
	if err != nil {
		return nil, nil, errs.NewMsg(errs.CodeParamInvalid, "unknown schedule time zone %q", sym.ScheduleTimeZone)
	}
	d := time.UnixMilli(startMS).In(loc).AddDate(0, 0, -8) // a session may cross into the range from the previous week
	var res []*banexg.TradingSession
	for day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc); day.UnixMilli() < endMS; day = day.AddDate(0, 0, 1) {
		for _, ss := range m.SessionsOn(day.Format(time.DateOnly)) {
			if ss.End > startMS && ss.Start < endMS {
				res = append(res, ss)
			}
		}
	}
	first, last := time.UnixMilli(startMS).In(loc).Year(), time.UnixMilli(endMS).In(loc).Year()
	for _, h := range sym.Holiday {
		hloc := loc
		if h.TimeZone != "" {
			if l, err := time.LoadLocation(h.TimeZone); err == nil {
				hloc = l
			}
		}
		day := time.Unix(h.HolidayDate*86400, 0).UTC()
		for y := first; y <= last; y++ {
			if !h.IsRecurring && y != day.Year() {
				continue
			}
			begin := time.Date(y, day.Month(), day.Day(), 0, 0, 0, 0, hloc)
			cutStart, cutEnd := begin, begin.AddDate(0, 0, 1)
			if h.StartSecond != 0 || h.EndSecond != 0 {
				cutStart, cutEnd = weekOffset(begin, h.StartSecond), weekOffset(begin, h.EndSecond)
			}
			res = subtract(res, cutStart.UnixMilli(), cutEnd.UnixMilli())
		}
	}
	slices.SortFunc(res, func(a, b *banexg.TradingSession) int { return int(a.Start - b.Start) })
	return res, loc, nil
}

// FetchCalendar lists the trading days of a symbol whose date (in the schedule time zone) lies between the dates of
// startMS and endMS, from its weekly schedule and the broker's holidays. market must be a symbol: the schedule is per
// instrument, an exchange code is an error. All sessions are regular; a schedule interval that runs through local
// midnight is cut there, so every date it trades on is a trading day with its own sessions (banexg.NormCalendar).
// The protocol does not say for which period the holiday list is complete: dates far from now are the weekly
// schedule minus the recurring holidays.
func (e *CTrader) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	m, err := e.GetMarket(market)
	if err != nil {
		return nil, err
	}
	sym, err := symOf(m)
	if err != nil {
		return nil, err
	}
	if endMS <= 0 || startMS <= 0 || endMS < startMS {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "FetchCalendar needs startMS and endMS")
	}
	loc, err_ := time.LoadLocation(sym.ScheduleTimeZone) // "" is UTC
	if err_ != nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "unknown schedule time zone %q", sym.ScheduleTimeZone)
	}
	span := banexg.DateSpanOf(startMS, endMS, loc)
	// whole local days, so that the sessions of the first and the last date are complete
	from, to := banexg.DateMS(span.From, loc), banexg.ClockMS(span.To, loc, 24*60)
	sessions, _, err := tradingSessions(m, sym, from, to)
	if err != nil {
		return nil, err
	}
	days := make([]*banexg.TradingDay, 0, len(sessions))
	for _, ss := range sessions {
		ss.Start, ss.End = max(ss.Start, from), min(ss.End, to)
		if ss.End > ss.Start {
			days = append(days, &banexg.TradingDay{Date: banexg.DateStr(ss.Start, loc), Sessions: []*banexg.TradingSession{ss}})
		}
	}
	if days, err = banexg.NormCalendar(days, loc); err != nil {
		return nil, err
	}
	return span.Clip(days), nil
}
