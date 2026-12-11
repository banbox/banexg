package tiger

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// marketCodeOf resolves the market argument of FetchCalendar: a symbol, a Tiger market (US/HK/CN/SG) or an
// exchange MIC; empty means US. Anything else is an error, not another market's calendar.
func (e *Tiger) marketCodeOf(market string) (string, *errs.Error) {
	up := strings.ToUpper(market)
	switch up {
	case "":
		return MktUS, nil
	case MktUS, MktHK, MktCN, MktSG:
		return up, nil
	}
	if mkt := marketOfMic(up); mkt != "" {
		return mkt, nil
	}
	if m, err := e.GetMarket(market); err == nil {
		return marketOf(m), nil
	}
	if i := strings.LastIndexByte(market, '.'); i > 0 { // a symbol that is not loaded: its suffix names the market
		if mkt := marketOfSuffix(market[i+1:]); mkt != "" {
			return mkt, nil
		}
	}
	return "", errs.NewMsg(errs.CodeUnsupportMarket, "tiger calendar does not know market %q", market)
}

// calendarDays builds the trading days of the rows of `trading_calendar`. Tiger only says whether a date is a trading
// day or an early close, so every day carries the regular session of the market (09:30-16:00 New York, 09:30-12:00
// and 13:00-16:00 Hong Kong, ...); an early close day is a HalfDay whose sessions are still the full ones, because the
// closing time is not in the source. Pre/after-hours are not listed.
func calendarDays(rows []CalendarDay, ref *banexg.MicInfo, span banexg.CalendarSpan) ([]*banexg.TradingDay, *errs.Error) {
	loc := ref.Loc()
	res := make([]*banexg.TradingDay, 0, len(rows))
	for _, d := range rows {
		if d.Type != dayTrading && d.Type != dayEarlyClose || banexg.DateMS(d.Date, loc) == 0 || !span.Contains(d.Date) {
			continue
		}
		td := &banexg.TradingDay{Date: d.Date, HalfDay: d.Type == dayEarlyClose}
		for _, iv := range ref.Sessions {
			td.Sessions = append(td.Sessions, &banexg.TradingSession{Kind: banexg.SessionRegular,
				Start: banexg.ClockMS(d.Date, loc, iv.Start), End: banexg.ClockMS(d.Date, loc, iv.End)})
		}
		res = append(res, td)
	}
	return banexg.NormCalendar(res, loc)
}

const (
	dayTrading    = "TRADING"
	dayEarlyClose = "EARLY_CLOSE"
)

// FetchCalendar returns the trading days of a market from `trading_calendar` (see calendarDays), for the inclusive
// dates of [startMS, endMS] in the market's zone; startMS <= 0 is now and endMS <= 0 is 30 days later. Every listed
// day is one the source reported as a trading day; the range Tiger serves is not documented here, so no
// CalendarSpanProvider is declared.
func (e *Tiger) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	mkt, err := e.marketCodeOf(market)
	if err != nil {
		return nil, err
	}
	ref := banexg.MicOf(marketInfos[mkt].mic)
	loc := ref.Loc()
	const dayMS = 24 * int64(time.Hour/time.Millisecond)
	if startMS <= 0 {
		startMS = e.MilliSeconds()
	}
	if endMS <= 0 {
		endMS = startMS + 30*dayMS
	}
	want := banexg.DateSpanOf(startMS, endMS, loc)
	args, err := e.quoteParams(params)
	if err != nil {
		return nil, err
	}
	args["market"] = mkt
	args["begin_date"] = want.From
	args["end_date"] = banexg.DateStr(banexg.ClockMS(want.To, loc, 24*60), loc) // end_date is exclusive
	rows, err := requestTo[[]CalendarDay](e, "FetchCalendar", MethodCalendar, args)
	if err != nil {
		return nil, err
	}
	return calendarDays(*rows, ref, want)
}

// parseDate reads a yyyy-MM-dd date (or unix ms) of a response as 00:00 in the zone, 0 when empty or invalid.
func parseDate(s utils.Str, zone string) int64 {
	text := string(s)
	if text == "" {
		return 0
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil && len(text) >= 12 {
		return n
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return 0
	}
	return banexg.DateMS(text[:min(len(text), 10)], loc)
}

// FetchCorpActions returns splits (Ratio = new shares per old share, to_factor / from_factor) and cash dividends
// with ex-date in [since, until] ascending. since<=0 starts from 2000, until<=0 means 90 days from now.
// Rights issues and the other action types are not available.
func (e *Tiger) FetchCorpActions(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.CorpAction, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if since <= 0 {
		since = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	}
	end := until
	if end <= 0 {
		end = e.MilliSeconds() + 90*24*int64(time.Hour/time.Millisecond)
	}
	var res []*banexg.CorpAction
	for _, typ := range []string{"split", "dividend"} {
		qa, err := e.quoteParams(args)
		if err != nil {
			return nil, err
		}
		qa["symbols"], qa["market"], qa["action_type"] = []string{market.ID}, marketOf(market), typ
		qa["begin_date"], qa["end_date"] = since, end
		raw, err := e.RequestData("FetchCorpActions", MethodCorpAction, qa)
		if err != nil {
			return nil, err
		}
		var byID map[string][]json.RawMessage
		if len(raw) > 0 && string(raw) != "null" {
			if err = utils.UnmarshalTo(raw, &byID); err != nil {
				return nil, err
			}
		}
		for _, row := range byID[market.ID] {
			it, info, err := utils.DecodeItem[CorpItem](row)
			if err != nil {
				return nil, err
			}
			act := &banexg.CorpAction{Symbol: market.Symbol, ExTime: parseDate(it.ExecuteDate, market.TimeZone),
				PayTime: parseDate(it.PayDate, market.TimeZone), Currency: it.Currency, Info: info}
			switch typ {
			case "split":
				if it.FromFactor <= 0 || it.ToFactor <= 0 {
					continue
				}
				act.Type, act.Ratio = banexg.CorpSplit, float64(it.ToFactor/it.FromFactor)
			default:
				act.Type, act.Cash = banexg.CorpDividend, float64(it.Amount)
			}
			if act.ExTime > 0 && act.ExTime >= since && (until <= 0 || act.ExTime <= until) {
				res = append(res, act)
			}
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].ExTime < res[j].ExTime })
	return res, nil
}
