package webull

import (
	"encoding/json"
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance reports one entry per account currency: Total is the net liquidation value of that currency
// (cash plus market value), Free is its cash balance. Equity is the net liquidation value, BuyingPower the currency buying_power.
func (e *Webull) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	raw, err := e.RequestData("FetchBalance", MethodGetBalance, args)
	if err != nil {
		return nil, err
	}
	bal, info, err := utils.DecodeItem[Balance](raw)
	if err != nil {
		return nil, err
	}
	res := &banexg.Balances{TimeStamp: e.MilliSeconds(), Assets: map[string]*banexg.Asset{}, Info: info}
	set := func(cur string, free, total, power float64) {
		res.Assets[cur] = &banexg.Asset{Code: cur, Free: free, Used: total - free, Total: total, Equity: total, BuyingPower: power}
	}
	for _, a := range bal.CurrencyAssets {
		set(a.Currency, float64(a.CashBalance), float64(a.NetLiquidationValue), float64(a.BuyingPower))
	}
	if len(res.Assets) == 0 && bal.TotalAssetCurrency != "" {
		set(bal.TotalAssetCurrency, 0, float64(bal.TotalNetLiquidationValue), 0)
	}
	return res.Init(), nil
}

func (e *Webull) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	raw, err := e.RequestData("FetchPositions", MethodGetPositions, args)
	if err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err = utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	res := make([]*banexg.Position, 0, len(rows))
	for _, row := range rows {
		p, info, err := utils.DecodeItem[Position](row)
		if err != nil {
			return nil, err
		}
		pos := e.parsePosition(p, info)
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func (e *Webull) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}

func (e *Webull) parsePosition(p *Position, info *banexg.Info) *banexg.Position {
	side := banexg.PosSideLong
	if p.Quantity < 0 {
		side = banexg.PosSideShort
	}
	return &banexg.Position{
		Symbol:        e.SymbolByID(p.Symbol, ""),
		TimeStamp:     e.MilliSeconds(),
		Side:          side,
		Contracts:     math.Abs(float64(p.Quantity)),
		Currency:      p.Currency,
		ContractSize:  1,
		EntryPrice:    float64(p.CostPrice),
		MarkPrice:     float64(p.LastPrice),
		Notional:      math.Abs(float64(p.MarketValue)),
		UnrealizedPnl: float64(p.UnrealizedPL),
		Percentage:    round8(float64(p.UnrealizedRate) * 100),
		MarginMode:    banexg.MarginCross,
		Info:          info,
	}
}
