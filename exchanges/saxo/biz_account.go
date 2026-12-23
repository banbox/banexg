package saxo

import (
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance reads the cash balance of the account in its currency: Total is CashBalance, Free
// CashAvailableForTrading, Used the difference; Asset.Equity/Margin/MarginFree are TotalValue,
// MarginUsedByCurrentPositions, MarginAvailableForTrading. Positions are not part of it, see FetchPositions.
func (e *Saxo) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	keys, err := e.keysOf(args)
	if err != nil {
		return nil, err
	}
	args["ClientKey"], args["AccountKey"] = keys.client, keys.account
	raw, err := e.call("FetchBalance", MethodBalance, args)
	if err != nil {
		return nil, err
	}
	b, info, err := utils.DecodeItem[Balance](raw)
	if err != nil {
		return nil, err
	}
	return balanceOf(b, info, e.MilliSeconds()), nil
}

func balanceOf(b *Balance, info *banexg.Info, now int64) *banexg.Balances {
	ccy := b.Currency
	// Total is the venue's account value (open profit of margined positions, UPol, included) without the
	// holdings of fully paid instruments, which stay positions.
	upl := float64(b.UnrealizedMarginProfitLoss)
	total, free := float64(b.TotalValue-b.NonMarginPositionsValue), float64(b.CashAvailableForTrading)
	if b.TotalValue == 0 {
		total = float64(b.CashBalance) + upl
	}
	return (&banexg.Balances{
		TimeStamp: now,
		Assets: map[string]*banexg.Asset{ccy: {Code: ccy, Free: free, Used: total - free, Total: total, UPol: upl,
			Equity: float64(b.TotalValue), Margin: float64(b.MarginUsedByCurrentPositions), MarginFree: float64(b.MarginAvailableForTrading)}},
		Info: info,
	}).Init()
}

// FetchAccountPositions returns the net positions of the account, one per instrument. Positions in
// instruments this adapter did not load (options, CFDs ...) are skipped.
func (e *Saxo) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, err := e.pages("FetchPositions", MethodNetPositions, utils.SafeParams(params), 1000)
	if err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeRows[NetPosition](rows)
	if err != nil {
		return nil, err
	}
	want := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, np := range items {
		m := e.marketOf(np.NetPositionBase.Uic, np.NetPositionBase.AssetType)
		if m == nil {
			continue
		}
		if _, ok := want[m.Symbol]; want != nil && !ok {
			continue
		}
		amt := float64(np.NetPositionBase.Amount)
		if amt == 0 {
			continue
		}
		side := "long"
		if amt < 0 {
			side = "short"
		}
		v := &np.NetPositionView
		// Exposure is in ExposureCurrency, the instrument's base currency for forex (EURUSD: EUR): use it only when
		// that is the quote currency, else value the position in the quote currency from the price.
		notional := math.Abs(amt) * float64(v.CurrentPrice)
		if v.ExposureCurrency == m.Quote && v.Exposure != 0 {
			notional = math.Abs(float64(v.Exposure))
		}
		res = append(res, &banexg.Position{
			ID: np.NetPositionId, Symbol: m.Symbol, TimeStamp: e.MilliSeconds(), Side: side, Contracts: math.Abs(amt), ContractSize: 1,
			EntryPrice: float64(v.AverageOpenPrice), MarkPrice: float64(v.CurrentPrice), Notional: notional, Currency: v.ExposureCurrency,
			UnrealizedPnl: float64(v.ProfitLossOnTrade), Leverage: 1, Info: infos[i],
		})
	}
	return res, nil
}

func (e *Saxo) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}

// sessionKinds maps Saxo exchange session states to trading session kinds; other states are not trading.
var sessionKinds = map[string]string{
	"AutomatedTrading": banexg.SessionRegular, "PitTrading": banexg.SessionRegular,
	"PreMarket": banexg.SessionPre, "PreTrading": banexg.SessionPre, "PreAutomatedTrading": banexg.SessionPre,
	"PostMarket": banexg.SessionPost, "PostTrading": banexg.SessionPost, "PostAutomatedTrading": banexg.SessionPost,
	"OpeningAuction": banexg.SessionOpenAuc, "OvernightMarket": banexg.SessionNight,
}

type scheduleSession struct {
	StartTime string `json:"StartTime"`
	EndTime   string `json:"EndTime"`
	State     string `json:"State"`
}

// calendarMarket resolves the market argument of the calendar methods: a symbol, or the MIC of a listing exchange
// (the first loaded instrument of it, by symbol).
func (e *Saxo) calendarMarket(market string) (*banexg.Market, *errs.Error) {
	mar, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	m := mar[market]
	if m == nil && market != "" {
		for _, c := range mar {
			if c.ExgReal == market && (m == nil || c.Symbol < m.Symbol) {
				m = c
			}
		}
	}
	if m == nil {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "unknown symbol or exchange %q", market)
	}
	return m, nil
}

// schedule fetches the trading schedule of an instrument: Saxo serves the sessions of the next few days only.
func (e *Saxo) schedule(api string, m *banexg.Market, params map[string]interface{}) ([]scheduleSession, *errs.Error) {
	uic, at := uicOf(m)
	args := utils.SafeParams(params)
	args["Uic"], args["AssetType"] = uic, at
	raw, err := e.call(api, MethodSchedule, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Sessions []scheduleSession `json:"Sessions"`
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	return rsp.Sessions, nil
}

// FetchCalendar returns the trading days of an instrument (market is a symbol, or a MIC: the first loaded
// instrument of that exchange is used) from its trading schedule. Saxo only serves the schedule of the next few
// days (FetchCalendarSpan tells which dates): days outside it are not returned, whatever startMS and endMS ask for
// (both <= 0: everything the schedule holds). The endpoint needs the "Restricted: Read" permission.
//
// Dates are in Market.TimeZone, the zone of the listing exchange; forex has none and uses UTC dates, its round the
// clock session being cut at 00:00 UTC. The overnight session (OvernightMarket) is listed as a night session under
// the date it ends on. Auction states other than the opening auction are not listed.
func (e *Saxo) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	m, err := e.calendarMarket(market)
	if err != nil {
		return nil, err
	}
	sessions, err := e.schedule("FetchCalendar", m, params)
	if err != nil {
		return nil, err
	}
	loc := m.Location()
	var days []*banexg.TradingDay
	for _, s := range sessions {
		kind, ok := sessionKinds[s.State]
		start, end := utils.ParseTimeMs(s.StartTime), utils.ParseTimeMs(s.EndTime)
		if !ok || end <= start {
			continue
		}
		date := banexg.DateStr(start, loc)
		if kind == banexg.SessionNight { // it precedes the day sessions of the date it ends on
			date = banexg.DateStr(end-1, loc)
		}
		days = append(days, &banexg.TradingDay{Date: date, Sessions: []*banexg.TradingSession{{Kind: kind, Start: start, End: end}}})
	}
	if days, err = banexg.NormCalendar(days, loc); err != nil {
		return nil, err
	}
	return banexg.DateSpanOf(startMS, endMS, loc).Clip(days), nil
}

// FetchCalendarSpan returns the dates (in the zone FetchCalendar uses) the trading schedule of an instrument
// currently covers, from the first to the last session Saxo lists, closed periods included. The first and the last
// date can be covered partly: the schedule starts and ends at session boundaries, not at midnight.
func (e *Saxo) FetchCalendarSpan(market string, params map[string]interface{}) (*banexg.CalendarSpan, *errs.Error) {
	m, err := e.calendarMarket(market)
	if err != nil {
		return nil, err
	}
	sessions, err := e.schedule("FetchCalendarSpan", m, params)
	if err != nil {
		return nil, err
	}
	var first, last int64
	for _, s := range sessions {
		start, end := utils.ParseTimeMs(s.StartTime), utils.ParseTimeMs(s.EndTime)
		if end <= start {
			continue
		}
		if first == 0 || start < first {
			first = start
		}
		last = max(last, end)
	}
	if first == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "empty trading schedule of %s", m.Symbol)
	}
	loc := m.Location()
	return &banexg.CalendarSpan{From: banexg.DateStr(first, loc), To: banexg.DateStr(last-1, loc)}, nil
}
