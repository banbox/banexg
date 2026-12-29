package cryptocom

import (
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// parseBalance converts the account item of private/user-balance or user.balance: Total is the quantity of each
// currency, Used the quantity reserved by open orders.
func parseBalance(b *BalanceRsp, info *banexg.Info) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, Info: info}
	for _, p := range b.Positions {
		total, used := float64(p.Quantity), float64(p.Reserved)
		if total == 0 && used == 0 {
			continue
		}
		res.Assets[p.Currency] = &banexg.Asset{Code: p.Currency, Total: total, Used: used, Free: total - used}
	}
	return res.Init()
}

// FetchBalance returns the currency balances of the unified account (negative quantities are borrowed amounts).
func (e *Cryptocom) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamMarket)
	items, infos, err := requestList[BalanceRsp](e, "FetchBalance", MethodUserBalance, args)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return (&banexg.Balances{Assets: map[string]*banexg.Asset{}}).Init(), nil
	}
	return parseBalance(items[0], infos[0]), nil
}

func (e *Cryptocom) parsePosition(p *PositionRsp, info *banexg.Info) *banexg.Position {
	qty := float64(p.Quantity)
	size := math.Abs(qty)
	side := banexg.PosSideLong
	if qty < 0 {
		side = banexg.PosSideShort
	}
	cost := float64(p.OpenPosCost)
	if cost == 0 {
		cost = float64(p.Cost)
	}
	m := e.MarketByID(p.Instrument, "")
	symbol, contractSize := p.Instrument, 1.0
	if m != nil {
		symbol, contractSize = m.Symbol, banexg.SizeMul(m)
	}
	var entry float64
	if qty != 0 {
		entry = math.Abs(cost / (qty * contractSize))
	}
	mark := float64(p.MarkPrice)
	notional := math.Abs(float64(p.Cost))
	if mark > 0 {
		notional = size * contractSize * mark
	}
	pos := &banexg.Position{
		Symbol: symbol, Side: side, Contracts: size * amountMul(m), ContractSize: contractSize, EntryPrice: entry,
		MarkPrice: mark, Notional: notional, Leverage: int(math.Round(float64(p.Leverage))),
		InitialMargin: float64(p.Margin), MaintMargin: float64(p.MaintMargin), UnrealizedPnl: float64(p.OpenPnl),
		LiquidationPrice: float64(p.LiqPrice), MarginMode: banexg.MarginCross, TimeStamp: int64(p.UpdateMs), Info: info,
	}
	if p.IsolType != "" {
		pos.Isolated, pos.MarginMode, pos.ID = true, banexg.MarginIsolated, string(p.IsolationID)
	}
	return pos
}

func (e *Cryptocom) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *Cryptocom) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

// fetchPositions lists the open positions; symbols filters them.
func (e *Cryptocom) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamMarket)
	delete(args, banexg.ParamSettleCoins)
	if len(symbols) == 1 {
		m, err := e.GetMarket(symbols[0])
		if err != nil {
			return nil, err
		}
		args["instrument_name"] = m.ID
	}
	items, infos, err := requestList[PositionRsp](e, caller, MethodGetPositions, args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		if it.Quantity == 0 {
			continue
		}
		pos := e.parsePosition(it, infos[i])
		if _, ok := set[pos.Symbol]; set == nil || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}
