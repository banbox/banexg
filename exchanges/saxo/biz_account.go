package saxo

import (
	"math"
	"time"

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
	total, free := float64(b.CashBalance), float64(b.CashAvailableForTrading)
	return (&banexg.Balances{
		TimeStamp: now,
		Assets: map[string]*banexg.Asset{ccy: {Code: ccy, Free: free, Used: total - free, Total: total, UPol: float64(b.UnrealizedMarginProfitLoss),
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
	"OpeningAuction": banexg.SessionOpenAuc,
}

// FetchCalendar returns the trading sessions of an instrument (market is a symbol, or a MIC: the first loaded
// instrument of that exchange is used) from the trading schedule between startMS and endMS (default: now to
// +14 days). The endpoint needs the "Restricted: Read" permission. Sessions are grouped by the exchange date
// (Market.TimeZone, UTC when unknown). Auction states other than the opening auction are not listed.
func (e *Saxo) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	mar, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	m := mar[market]
	if m == nil {
		for _, c := range mar {
			if c.ExgReal == market && (m == nil || c.Symbol < m.Symbol) {
				m = c
			}
		}
	}
	if m == nil {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "unknown symbol or exchange %q", market)
	}
	uic, at := uicOf(m)
	args := utils.SafeParams(params)
	args["Uic"], args["AssetType"] = uic, at
	raw, err := e.call("FetchCalendar", MethodSchedule, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Sessions []struct {
			StartTime string `json:"StartTime"`
			EndTime   string `json:"EndTime"`
			State     string `json:"State"`
		} `json:"Sessions"`
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	if startMS <= 0 {
		startMS = e.MilliSeconds()
	}
	if endMS <= 0 {
		endMS = startMS + 14*24*3600*1000
	}
	loc := m.Location()
	var days []*banexg.TradingDay
	byDate := map[string]*banexg.TradingDay{}
	for _, s := range rsp.Sessions {
		kind, ok := sessionKinds[s.State]
		start, end := utils.ParseTimeMs(s.StartTime), utils.ParseTimeMs(s.EndTime)
		if !ok || end <= startMS || start >= endMS || end <= start {
			continue
		}
		date := time.UnixMilli(start).In(loc).Format("2006-01-02")
		day := byDate[date]
		if day == nil {
			day = &banexg.TradingDay{Date: date}
			byDate[date] = day
			days = append(days, day)
		}
		if n := len(day.Sessions); n > 0 && day.Sessions[n-1].Kind == kind && day.Sessions[n-1].End == start {
			day.Sessions[n-1].End = end
		} else {
			day.Sessions = append(day.Sessions, &banexg.TradingSession{Kind: kind, Start: start, End: end})
		}
	}
	return days, nil
}
