package alpaca

import (
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance reports the USD account: Total is equity (cash plus market value of positions), Free is cash.
// Asset carries equity, initial_margin and buying_power.
func (e *Alpaca) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	acc, info, err := banexg.RequestItem[Account](e.Exchange, "FetchBalance", MethodGetAccount, utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	cur := acc.Currency
	if cur == "" {
		cur = usdCode
	}
	total, free := float64(acc.Equity), float64(acc.Cash)
	return (&banexg.Balances{
		TimeStamp: e.MilliSeconds(),
		Assets: map[string]*banexg.Asset{cur: {Code: cur, Free: free, Used: total - free, Total: total,
			Equity: total, Margin: float64(acc.InitialMargin), BuyingPower: float64(acc.BuyingPower)}},
		Info: info,
	}).Init(), nil
}

func (e *Alpaca) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	items, infos, err := banexg.RequestList[Position](e.Exchange, "FetchPositions", MethodGetPositions, utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	res := make([]*banexg.Position, 0, len(items))
	for i, p := range items {
		pos := e.parsePosition(p, infos[i])
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func (e *Alpaca) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}

func (e *Alpaca) parsePosition(p *Position, info *banexg.Info) *banexg.Position {
	qty := math.Abs(float64(p.Qty))
	side := banexg.PosSideLong
	if p.Side == "short" {
		side = banexg.PosSideShort
	}
	return &banexg.Position{
		Symbol:        e.SymbolByID(p.Symbol, ""),
		TimeStamp:     e.MilliSeconds(),
		Side:          side,
		Contracts:     qty,
		Frozen:        max(qty-math.Abs(float64(p.QtyAvailable)), 0),
		ContractSize:  1,
		EntryPrice:    float64(p.AvgEntryPrice),
		MarkPrice:     float64(p.CurrentPrice),
		Notional:      math.Abs(float64(p.MarketValue)),
		UnrealizedPnl: float64(p.UnrealizedPl),
		Percentage:    float64(p.UnrealizedPlc) * 100,
		MarginMode:    banexg.MarginCross,
		Info:          info,
	}
}
