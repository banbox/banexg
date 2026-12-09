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
// exchange MIC; empty means US.
func (e *Tiger) marketCodeOf(market string) string {
	up := strings.ToUpper(market)
	switch up {
	case "":
		return MktUS
	case MktUS, MktHK, MktCN, MktSG:
		return up
	}
	if mkt := marketOfMic(up); mkt != "" {
		return mkt
	}
	if m, err := e.GetMarket(market); err == nil {
		return marketOf(m)
	}
	return marketOfSymbol(market)
}

// FetchCalendar returns the trading days of a market from `trading_calendar`. Tiger only says whether a date is a
// trading day, so every day carries the regular session of the market (09:30-16:00 New York, 09:30-12:00 and
// 13:00-16:00 Hong Kong, ...); early closes are not known (HalfDay stays false) and pre/after-hours are not listed.
func (e *Tiger) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	mkt := e.marketCodeOf(market)
	ref := banexg.MicOf(marketInfos[mkt].mic)
	loc := ref.Loc()
	if startMS <= 0 {
		startMS = e.MilliSeconds()
	}
	if endMS <= 0 {
		endMS = startMS + 30*24*int64(time.Hour/time.Millisecond)
	}
	args, err := e.quoteParams(params)
	if err != nil {
		return nil, err
	}
	args["market"] = mkt
	args["begin_date"] = banexg.DateStr(startMS, loc)
	args["end_date"] = banexg.DateStr(endMS+24*int64(time.Hour/time.Millisecond), loc) // end_date is exclusive
	rows, err := requestTo[[]CalendarDay](e, "FetchCalendar", MethodCalendar, args)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.TradingDay, 0, len(*rows))
	for _, d := range *rows {
		if d.Type != "TRADING" {
			continue
		}
		if banexg.DateMS(d.Date, loc) == 0 {
			continue
		}
		td := &banexg.TradingDay{Date: d.Date}
		for _, iv := range ref.Sessions {
			td.Sessions = append(td.Sessions, &banexg.TradingSession{Kind: banexg.SessionRegular,
				Start: banexg.ClockMS(d.Date, loc, iv.Start), End: banexg.ClockMS(d.Date, loc, iv.End)})
		}
		res = append(res, td)
	}
	return res, nil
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
