package banexg

import (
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

// CalendarProvider is an optional capability of venues whose markets are not open 24x7
// (stocks, futures, forex). market is a symbol, or an exchange code (Market.ExgReal)
// when the calendar is the same for every instrument on it. Non-trading days are omitted.
type CalendarProvider interface {
	FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*TradingDay, *errs.Error)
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
