package alpaca

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	defMarket     = "XNYS"
	halfDayMaxLen = 6 * time.Hour // a regular session is 6.5h; early closes are shorter
	// Alpaca filters corporate actions by process_date (often the pay date), not by ex-date: look this far past the
	// requested end so actions whose ex-date is inside the range are found.
	corpProcessLag = 90 * 24 * time.Hour
	corpPageMax    = 1000
	corpTypes      = "forward_split,reverse_split,stock_dividend,cash_dividend"
)

// FetchCalendar returns the trading days of a market from GET /v3/calendar/{market} with the pre-market,
// regular, after-hours and overnight sessions (the overnight session is listed under the date Alpaca gives it: the
// trade date it leads into). market is a symbol of a loaded market (its exchange MIC is used) or an ISO 10383 MIC
// such as XNYS; empty means XNYS; anything else is CodeUnsupportMarket (a MIC Alpaca has no calendar for fails at
// Alpaca). Alpaca documents the calendars of many exchanges, but only US stocks are traded here. The days are those
// with a date in [date(startMS), date(endMS)] in the market's zone; a bound <= 0 is left to Alpaca's default.
func (e *Alpaca) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	args := utils.SafeParams(params)
	mic := strings.ToUpper(market)
	if mic == "" {
		mic = defMarket
	} else if m, err := e.GetMarket(market); err == nil {
		mic = m.ExgReal
	} else if strings.Contains(market, ".") { // an unknown symbol, not a MIC
		return nil, err
	} else if banexg.ExchangeMIC(mic) != mic {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "alpaca calendar needs a symbol or a MIC, got %q", market)
	}
	loc := banexg.NYLoc
	if info := banexg.MicOf(mic); info != nil {
		loc = info.Loc()
	}
	args["market"] = mic
	if startMS > 0 {
		args["start"] = banexg.DateStr(startMS, loc)
	}
	if endMS > 0 {
		args["end"] = banexg.DateStr(endMS, loc)
	}
	raw, err := e.RequestData("FetchCalendar", MethodGetCalendar, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Calendar []CalendarDay `json:"calendar"`
		Market   struct {
			Timezone string `json:"timezone"`
		} `json:"market"`
	}
	if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	if tz, err_ := time.LoadLocation(rsp.Market.Timezone); err_ == nil && rsp.Market.Timezone != "" {
		loc = tz
	}
	res := make([]*banexg.TradingDay, len(rsp.Calendar))
	for i := range rsp.Calendar {
		res[i] = parseCalendarDay(&rsp.Calendar[i])
	}
	if res, err = banexg.NormCalendar(res, loc); err != nil {
		return nil, err
	}
	return banexg.DateSpanOf(startMS, endMS, loc).Clip(res), nil
}

func parseCalendarDay(d *CalendarDay) *banexg.TradingDay {
	day := &banexg.TradingDay{Date: d.Date}
	add := func(kind, start, end string) {
		if s, e := utils.ParseTimeMs(start), utils.ParseTimeMs(end); s > 0 && e > s {
			day.Sessions = append(day.Sessions, &banexg.TradingSession{Kind: kind, Start: s, End: e})
		}
	}
	add(banexg.SessionNight, d.OvernightStart, d.OvernightEnd)
	add(banexg.SessionPre, d.PreStart, d.PreEnd)
	add(banexg.SessionRegular, d.CoreStart, d.CoreEnd)
	add(banexg.SessionPost, d.PostStart, d.PostEnd)
	core := utils.ParseTimeMs(d.CoreEnd) - utils.ParseTimeMs(d.CoreStart)
	day.HalfDay = core > 0 && time.Duration(core)*time.Millisecond < halfDayMaxLen
	return day
}

// FetchCorpActions returns splits (forward and reverse), stock dividends (Ratio 1+rate) and cash dividends
// with ex-date in [since, until] ascending. Spin-offs, mergers and the other Alpaca action types have no
// banexg equivalent and are skipped. since<=0 starts from 2000, until<=0 means no upper bound.
func (e *Alpaca) FetchCorpActions(symbol string, since, until int64, params map[string]interface{}) ([]*banexg.CorpAction, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args = e.dataArgs(args)
	args["symbols"], args["types"], args["sort"], args["limit"] = market.ID, corpTypes, "asc", corpPageMax
	args["start"] = "2000-01-01"
	if since > 0 {
		args["start"] = banexg.DateStr(since, banexg.NYLoc)
	}
	if until > 0 {
		args["end"] = banexg.DateStr(until+corpProcessLag.Milliseconds(), banexg.NYLoc)
	} else {
		args["end"] = banexg.DateStr(e.MilliSeconds()+corpProcessLag.Milliseconds(), banexg.NYLoc)
	}
	var res []*banexg.CorpAction
	for {
		raw, err := e.RequestData("FetchCorpActions", MethodGetCorpActions, args)
		if err != nil {
			return nil, err
		}
		var rsp CorpActionsResp
		if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err_)
		}
		groups := []struct {
			rows []json.RawMessage
			typ  string
		}{
			{rsp.Actions.ForwardSplits, banexg.CorpSplit}, {rsp.Actions.ReverseSplits, banexg.CorpSplit},
			{rsp.Actions.StockDividends, banexg.CorpSplit}, {rsp.Actions.CashDividends, banexg.CorpDividend},
		}
		for gi, g := range groups {
			for _, row := range g.rows {
				item, info, err := utils.DecodeItem[CorpActionItem](row)
				if err != nil {
					return nil, err
				}
				act := parseCorpAction(market.Symbol, g.typ, gi == 2, item, info)
				if act.ExTime > 0 && act.ExTime >= since && (until <= 0 || act.ExTime <= until) {
					res = append(res, act)
				}
			}
		}
		if rsp.NextPageToken == "" {
			break
		}
		args["page_token"] = rsp.NextPageToken
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].ExTime < res[j].ExTime })
	return res, nil
}

// parseCorpAction converts one Alpaca record. Splits carry new_rate/old_rate (shares after per shares before);
// stock dividends carry rate (new shares per held share).
func parseCorpAction(symbol, typ string, stockDiv bool, it *CorpActionItem, info *banexg.Info) *banexg.CorpAction {
	act := &banexg.CorpAction{
		Symbol:   symbol,
		Type:     typ,
		ExTime:   banexg.DateMS(it.ExDate, banexg.NYLoc),
		PayTime:  banexg.DateMS(it.PayableDate, banexg.NYLoc),
		Currency: it.Currency,
		Info:     info,
	}
	if act.Currency == "" {
		act.Currency = usdCode
	}
	switch {
	case typ == banexg.CorpDividend:
		act.Cash = float64(it.Rate)
	case stockDiv:
		act.Ratio = 1 + float64(it.Rate)
	case it.OldRate > 0:
		act.Ratio = float64(it.NewRate / it.OldRate)
	}
	return act
}
