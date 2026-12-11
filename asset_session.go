package banexg

import (
	"sort"
	"time"
	_ "time/tzdata" // exchange calendars need zone data on hosts without a tz database

	"github.com/banbox/banexg/errs"
)

// Asset classes for Market.Asset. Empty means crypto (the historical default).
const (
	AssetCrypto = "crypto"
	AssetStock  = "stock"
	AssetETF    = "etf"
	AssetIndex  = "index"
	AssetFuture = "future" // exchange-traded dated futures (commodity, financial)
	AssetForex  = "forex"
	AssetCFD    = "cfd"
	AssetBond   = "bond"
)

// Trading session kinds.
const (
	SessionPre      = "pre"      // pre-market continuous trading
	SessionOpenAuc  = "open_auc" // opening call auction
	SessionRegular  = "regular"
	SessionCloseAuc = "close_auc" // closing call auction
	SessionPost     = "post"      // after-hours
	SessionNight    = "night"     // overnight / night session (belongs to the TradingDay it is listed under)
)

// TradingSession is one continuous trading interval, [Start, End) in unix milliseconds.
type TradingSession struct {
	Kind  string `json:"kind"`
	Start int64  `json:"start"`
	End   int64  `json:"end"`
}

// SessionSpec is a recurring trading session of a market, in Market.TimeZone local time. It is a template: the
// concrete sessions of a date (holidays, half days) come from CalendarProvider.
type SessionSpec struct {
	Kind  string `json:"kind"`  // SessionRegular/SessionPre/SessionPost/SessionOpenAuc/SessionCloseAuc/SessionNight
	Days  uint8  `json:"days"`  // weekdays the session starts on, bit i = time.Weekday(i); 0 = every trading day
	Start int    `json:"start"` // minutes from local midnight of the start day
	End   int    `json:"end"`   // minutes from the same midnight; > 1440 when it ends on a later day
}

// SessionsOn expands the session templates that start on the given local date ("2006-01-02") into concrete
// sessions (UTC ms). Night sessions are returned under their start date; the caller assigns them to the next trading day.
func (m *Market) SessionsOn(date string) []*TradingSession {
	loc := m.Location()
	t, err := time.ParseInLocation(time.DateOnly, date, loc)
	if err != nil {
		return nil
	}
	var res []*TradingSession
	for _, s := range m.Sessions {
		if s.Days != 0 && s.Days&(1<<t.Weekday()) == 0 {
			continue
		}
		res = append(res, &TradingSession{Kind: s.Kind, Start: ClockMS(date, loc, s.Start), End: ClockMS(date, loc, s.End)})
	}
	return res
}

// Values of ParamSession and Order.Session: the sessions an order may fill in.
const (
	OrdSessionRegular = ""      // regular session only
	OrdSessionExt     = "ext"   // regular plus pre-market and after-hours
	OrdSessionNight   = "night" // overnight / night session only
	OrdSessionAll     = "all"   // every session including overnight
)

// TradingDay is the sessions of one exchange trading day. Date is the trading date
// (YYYY-MM-DD in the exchange's time zone); a night session that starts on the previous
// calendar day is listed under the trading day it settles in.
type TradingDay struct {
	Date     string            `json:"date"`
	HalfDay  bool              `json:"halfDay"`
	Sessions []*TradingSession `json:"sessions"`
}

// CalendarProvider is an optional capability of venues whose markets are not open 24x7 (stocks, futures, forex).
//
// The contract every adapter keeps (NormCalendar enforces it, CheckCalendar verifies it):
//
//   - market is a standard symbol (the sessions are those of that instrument), an ISO 10383 MIC, or an exchange
//     code the adapter itself uses as Market.ExgReal (the calendar shared by the instruments of that exchange). A
//     value the adapter does not know is an error (CodeUnsupportMarket / CodeSymbolInvalid), never another market's
//     calendar.
//   - The result holds the trading days whose Date lies in [date(startMS), date(endMS)] in the calendar's time zone,
//     both ends included. startMS <= 0 and endMS <= 0 mean the adapter's documented default.
//   - Days are ascending by Date and unique; non-trading days are omitted.
//   - Sessions of a day are ascending by Start, End > Start, and sessions of one kind neither overlap nor touch.
//   - Every session is listed under the trading day it settles in: a SessionNight precedes the day sessions of the
//     day it is listed under (Friday's night session is under Monday), every other kind lies inside the local
//     calendar date (a session that trades through local midnight is cut there, each piece under its own date).
//   - A night session that the exchange does not open (China futures on the eve of a holiday) is not listed.
//   - Either every day has sessions or none has: a provider that only knows the dates returns days without
//     sessions, and the caller expands Market.Sessions onto them (ExpandSessions).
//   - Only real knowledge is returned: dates outside the range whose holidays the source knows are left out, not
//     answered as plain weekdays. CalendarSpanProvider tells that range.
type CalendarProvider interface {
	FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*TradingDay, *errs.Error)
}

// CalendarSpan is the date range (YYYY-MM-DD in the calendar's time zone, both included) for which a provider knows
// the real trading days. An empty bound is open: the source has no fixed limit on that side.
type CalendarSpan struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Contains reports whether date (YYYY-MM-DD) is inside the span.
func (s CalendarSpan) Contains(date string) bool {
	return (s.From == "" || date >= s.From) && (s.To == "" || date <= s.To)
}

// Clip returns the days whose Date is inside the span, keeping the order.
func (s CalendarSpan) Clip(days []*TradingDay) []*TradingDay {
	res := days[:0:0]
	for _, d := range days {
		if d != nil && s.Contains(d.Date) {
			res = append(res, d)
		}
	}
	return res
}

// CalendarSpanProvider is an optional capability of a CalendarProvider whose knowledge is bounded (holidays of the
// current year only, upcoming holidays only ...). FetchCalendar of such a venue returns nothing outside the span.
// market is as for FetchCalendar. A CalendarProvider without it knows every date it is asked for or returns an error.
type CalendarSpanProvider interface {
	FetchCalendarSpan(market string, params map[string]interface{}) (*CalendarSpan, *errs.Error)
}

var sessionKinds = map[string]bool{SessionPre: true, SessionOpenAuc: true, SessionRegular: true, SessionCloseAuc: true,
	SessionPost: true, SessionNight: true}

// DateSpanOf is the span of the local dates of [startMS, endMS] in loc; a bound <= 0 is open.
func DateSpanOf(startMS, endMS int64, loc *time.Location) CalendarSpan {
	var s CalendarSpan
	if startMS > 0 {
		s.From = DateStr(startMS, loc)
	}
	if endMS > 0 {
		s.To = DateStr(endMS, loc)
	}
	return s
}

// NormCalendar brings the trading days an adapter built into the form the CalendarProvider contract requires, in
// the time zone loc of the calendar. It
//
//   - drops nil entries, merges days listed twice (HalfDay when any is), sorts days by Date;
//   - cuts every session that is not a night session at each local midnight it trades through and lists each piece
//     under the date it trades on (which becomes a trading day when it was not listed);
//   - sorts the sessions of a day by Start and merges sessions of one kind that overlap or touch.
//
// It does not guess: an invalid date, an unknown kind, a session with End <= Start, a night session that does not
// precede the day sessions of its day (it was listed under its start date: the adapter has to decide which trading
// day it belongs to, and whether it trades at all), or days with and without sessions mixed are errors.
func NormCalendar(days []*TradingDay, loc *time.Location) ([]*TradingDay, *errs.Error) {
	if loc == nil {
		loc = time.UTC
	}
	byDate := make(map[string]*TradingDay, len(days))
	get := func(date string) *TradingDay {
		d := byDate[date]
		if d == nil {
			d = &TradingDay{Date: date}
			byDate[date] = d
		}
		return d
	}
	empty, total := 0, 0
	for _, d := range days {
		if d == nil {
			continue
		}
		t, err := time.ParseInLocation(time.DateOnly, d.Date, loc)
		if err != nil {
			return nil, errs.NewMsg(errs.CodeInvalidData, "calendar: invalid trading date %q", d.Date)
		}
		total++
		day := get(d.Date)
		day.HalfDay = day.HalfDay || d.HalfDay
		if len(d.Sessions) == 0 {
			empty++
		}
		for _, s := range d.Sessions {
			if s == nil {
				continue
			}
			if !sessionKinds[s.Kind] {
				return nil, errs.NewMsg(errs.CodeInvalidData, "calendar: day %s: unknown session kind %q", d.Date, s.Kind)
			}
			if s.End <= s.Start {
				return nil, errs.NewMsg(errs.CodeInvalidData, "calendar: day %s: %s session ends before it starts", d.Date, s.Kind)
			}
			if s.Kind == SessionNight {
				day.Sessions = append(day.Sessions, &TradingSession{Kind: s.Kind, Start: s.Start, End: s.End})
				continue
			}
			// a day session is cut at every local midnight, the first piece stays under the date it starts on
			cur := time.UnixMilli(s.Start).In(loc)
			cur = time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, loc)
			if cur.Before(t) { // starts before its date: it is listed under the date it settles in, keep the head there
				cur = t
			}
			start := s.Start
			for start < s.End {
				next := time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, loc)
				end := min(s.End, next.UnixMilli())
				if end > start {
					piece := get(cur.Format(time.DateOnly))
					piece.Sessions = append(piece.Sessions, &TradingSession{Kind: s.Kind, Start: start, End: end})
				}
				start, cur = end, next
			}
		}
	}
	if empty > 0 && empty != total {
		return nil, errs.NewMsg(errs.CodeInvalidData, "calendar: %d of %d trading days have no sessions", empty, total)
	}
	res := make([]*TradingDay, 0, len(byDate))
	for _, d := range byDate {
		sort.SliceStable(d.Sessions, func(i, j int) bool {
			a, b := d.Sessions[i], d.Sessions[j]
			if a.Start != b.Start {
				return a.Start < b.Start
			}
			return a.Kind < b.Kind
		})
		merged := d.Sessions[:0]
		for _, s := range d.Sessions {
			dup := false
			for _, m := range merged {
				if m.Kind == s.Kind && s.Start <= m.End {
					m.End, dup = max(m.End, s.End), true
					break
				}
			}
			if !dup {
				merged = append(merged, s)
			}
		}
		d.Sessions = merged
		res = append(res, d)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Date < res[j].Date })
	if err := CheckCalendar(res, loc); err != nil {
		return nil, err
	}
	return res, nil
}

// CheckCalendar verifies the CalendarProvider contract on a result (see CalendarProvider) without changing it.
func CheckCalendar(days []*TradingDay, loc *time.Location) *errs.Error {
	if loc == nil {
		loc = time.UTC
	}
	bad := func(format string, args ...interface{}) *errs.Error {
		return errs.NewMsg(errs.CodeInvalidData, "calendar: "+format, args...)
	}
	empty := 0
	var lastEnd int64
	for i, d := range days {
		if d == nil {
			return bad("nil day at %d", i)
		}
		t, err := time.ParseInLocation(time.DateOnly, d.Date, loc)
		if err != nil {
			return bad("invalid trading date %q", d.Date)
		}
		if i > 0 && d.Date <= days[i-1].Date {
			return bad("day %s is not after %s", d.Date, days[i-1].Date)
		}
		if len(d.Sessions) == 0 {
			empty++
			continue
		}
		dayStart := t.UnixMilli()
		dayEnd := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc).UnixMilli()
		firstDay := int64(-1)
		for _, s := range d.Sessions {
			if s != nil && s.Kind != SessionNight && (firstDay < 0 || s.Start < firstDay) {
				firstDay = s.Start
			}
		}
		for j, s := range d.Sessions {
			switch {
			case s == nil:
				return bad("day %s: nil session", d.Date)
			case !sessionKinds[s.Kind]:
				return bad("day %s: unknown session kind %q", d.Date, s.Kind)
			case s.End <= s.Start:
				return bad("day %s: %s session ends before it starts", d.Date, s.Kind)
			case j > 0 && s.Start < d.Sessions[j-1].Start:
				return bad("day %s: sessions are not sorted", d.Date)
			case s.Kind == SessionNight && (firstDay >= 0 && s.Start >= firstDay || firstDay < 0 && s.Start >= dayEnd):
				return bad("day %s: night session is listed under its start date, not the day it settles in", d.Date)
			case s.Kind != SessionNight && (s.Start < dayStart || s.End > dayEnd):
				return bad("day %s: %s session leaves the date", d.Date, s.Kind)
			case s.Start < lastEnd && s.Kind == SessionNight:
				return bad("day %s: night session starts before the previous trading day ends", d.Date)
			}
			for _, o := range d.Sessions[:j] {
				if o.Kind == s.Kind && s.Start <= o.End {
					return bad("day %s: %s sessions overlap or touch", d.Date, s.Kind)
				}
			}
		}
		for _, s := range d.Sessions {
			lastEnd = max(lastEnd, s.End)
		}
	}
	if empty > 0 && empty != len(days) {
		return bad("%d of %d trading days have no sessions", empty, len(days))
	}
	return nil
}

// ExpandSessions lists the sessions of known trading dates from recurring session templates (Market.Sessions, local
// time of loc): the tool of adapters whose source gives the trading dates and a daily template. dates are trading
// dates (YYYY-MM-DD) ascending; prev is the trading date before dates[0], "" when unknown (the first day then gets
// no night session). A template with a weekday mask applies to the dates (night: start dates) it names.
//
// Day sessions go under their date. A night session starts on the previous trading date and is listed under the
// date it settles in. eveOfHoliday says whether the night session still opens when a non-weekend closed day lies
// between the two trading dates: false for exchanges that cancel the night session on the eve of a holiday (China
// futures), true for those that open it. The result still has to pass NormCalendar (half days are the caller's).
func ExpandSessions(specs []SessionSpec, loc *time.Location, dates []string, prev string, eveOfHoliday bool) []*TradingDay {
	m := &Market{Sessions: specs}
	on := func(date string, night bool) []*TradingSession {
		t, err := time.ParseInLocation(time.DateOnly, date, loc)
		if err != nil {
			return nil
		}
		var res []*TradingSession
		for _, s := range m.Sessions {
			if (s.Kind == SessionNight) != night || s.Days != 0 && s.Days&(1<<t.Weekday()) == 0 {
				continue
			}
			res = append(res, &TradingSession{Kind: s.Kind, Start: ClockMS(date, loc, s.Start), End: ClockMS(date, loc, s.End)})
		}
		return res
	}
	res := make([]*TradingDay, 0, len(dates))
	for _, date := range dates {
		day := &TradingDay{Date: date}
		if prev != "" && (eveOfHoliday || onlyWeekendBetween(prev, date)) {
			day.Sessions = on(prev, true)
		}
		day.Sessions = append(day.Sessions, on(date, false)...)
		res = append(res, day)
		prev = date
	}
	return res
}

// onlyWeekendBetween reports whether every calendar day strictly between two dates is a Saturday or a Sunday.
func onlyWeekendBetween(from, to string) bool {
	a, err1 := time.Parse(time.DateOnly, from)
	b, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil || !a.Before(b) {
		return false
	}
	for d := a.AddDate(0, 0, 1); d.Before(b); d = d.AddDate(0, 0, 1) {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			return false
		}
	}
	return true
}

// US equity day, as minutes from 00:00 New York time (TimeZone TZNewYork). The regular session is the Sessions of
// the US MICs (mic.go); pre-market and after-hours are only reported as sessions by CalendarProvider.
const (
	TZNewYork     = "America/New_York"
	USPreStartMin = 4 * 60    // pre-market opens
	USOpenMin     = 9*60 + 30 // regular session opens
	USCloseMin    = 16 * 60   // regular session closes
	USPostEndMin  = 20 * 60   // after-hours ends
	msPerMin      = int64(60000)
)

// NYLoc is the New York time zone: US market dates and sessions are in it.
var NYLoc, _ = time.LoadLocation(TZNewYork)

// DateStr returns the calendar date (YYYY-MM-DD) in loc of unix milliseconds.
func DateStr(ms int64, loc *time.Location) string {
	return time.UnixMilli(ms).In(loc).Format(time.DateOnly)
}

// DateMS returns the unix milliseconds of 00:00 in loc of a YYYY-MM-DD date (0 when invalid).
func DateMS(date string, loc *time.Location) int64 {
	if len(date) > 10 { // tolerate a trailing time part such as "2024-01-02 00:00:00"
		date = date[:10]
	}
	t, err := time.ParseInLocation(time.DateOnly, date, loc)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// ClockMS returns the unix milliseconds of the wall clock minutes after 00:00 in loc of a YYYY-MM-DD date.
// minutes may be negative or exceed a day (the previous or next day), and DST days stay correct.
func ClockMS(date string, loc *time.Location, minutes int) int64 {
	t, _ := time.ParseInLocation(time.DateOnly, date, loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, minutes, 0, 0, loc).UnixMilli()
}
