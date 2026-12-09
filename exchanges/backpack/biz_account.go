package backpack

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance returns the unified margin account balances (one set for spot and perpetuals).
// Used is the quantity locked by open orders plus staked funds, so that Free + Used = Total.
func (e *Backpack) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	raw, err := e.RequestData("FetchBalance", MethodGetCapital, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	return parseBalances(e, raw)
}

func parseBalances(e *Backpack, raw json.RawMessage) (*banexg.Balances, *errs.Error) {
	var items map[string]*Balance
	if err := utils.UnmarshalTo(raw, &items); err != nil {
		return nil, err
	}
	res := &banexg.Balances{Assets: make(map[string]*banexg.Asset, len(items))}
	for id, b := range items {
		code := e.SafeCurrencyCode(id)
		res.Assets[code] = &banexg.Asset{Code: code, Free: float64(b.Available), Used: float64(b.Locked + b.Staked),
			Total: float64(b.Available + b.Locked + b.Staked)}
	}
	res.Info = banexg.NewInfo(raw)
	return res.Init(), nil
}

func (e *Backpack) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *Backpack) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

// fetchPositions lists the open perpetual positions (every Backpack position is a cross margin perp position).
func (e *Backpack) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	req := banexg.AccParams(args)
	if len(symbols) == 1 {
		m, err := e.GetMarket(symbols[0])
		if err != nil {
			return nil, err
		}
		req["symbol"] = m.ID
	}
	items, infos, err := banexg.RequestList[Position](e.Exchange, caller, MethodGetPositions, req)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		pos := parsePosition(e, it, infos[i])
		if _, ok := set[pos.Symbol]; (len(set) == 0 || ok) && pos.Contracts > 0 {
			res = append(res, pos)
		}
	}
	return res, nil
}

func parsePosition(e *Backpack, p *Position, info *banexg.Info) *banexg.Position {
	res := newPosition(e, p.Symbol, float64(p.NetQuantity), float64(p.EntryPrice), float64(p.MarkPrice),
		float64(p.PnlUnrealized), float64(p.Imf), float64(p.Mmf))
	res.ID, res.LiquidationPrice, res.Info = p.PositionId, float64(p.EstLiquidationPrice), info
	return res
}

// newPosition builds a cross margin position from a signed net quantity; the leverage is derived from the
// initial margin fraction (1 / imf).
func newPosition(e *Backpack, symbolId string, qty, entry, mark, upnl, imf, mmf float64) *banexg.Position {
	side := banexg.PosSideLong
	if qty < 0 {
		side = banexg.PosSideShort
	}
	notional := math.Abs(qty) * mark
	lev := 0
	if imf > 0 {
		lev = int(math.Round(1 / imf))
	}
	return &banexg.Position{
		Symbol:           e.symbolOf(symbolId),
		TimeStamp:        e.MilliSeconds(),
		Side:             side,
		Contracts:        math.Abs(qty),
		ContractSize:     1,
		EntryPrice:       entry,
		MarkPrice:        mark,
		Notional:         notional,
		Leverage:         lev,
		InitialMargin:    imf * notional,
		MaintMargin:      mmf * notional,
		InitialMarginPct: imf,
		MaintMarginPct:   mmf,
		Collateral:       imf*notional + upnl,
		UnrealizedPnl:    upnl,
		MarginMode:       banexg.MarginCross,
	}
}

// FetchIncomeHistory returns funding payments (inType "" or "FUNDING_FEE"/"funding"), ascending by time.
// Backpack has no other account ledger endpoint.
func (e *Backpack) FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	if t := strings.ToLower(inType); t != "" && t != "funding" && t != strings.ToLower(IncomeFunding) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "backpack income history supports funding payments only, got: %s", inType)
	}
	args, market, err := e.LoadArgsMarketOpt(symbol, params)
	if err != nil {
		return nil, err
	}
	base := banexg.AccParams(args, "sortDirection", "Desc")
	if market != nil {
		base["symbol"] = market.ID
	}
	rows, err := pageHistory[FundingPayment](e, banexg.ApiFetchIncomeHistory, MethodGetFundingHistory, base, 1000, since, limit,
		func(r *FundingPayment) int64 { return parseTime(r.IntervalEndTime) })
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Income, 0, len(rows))
	for _, r := range rows {
		res = append(res, &banexg.Income{Symbol: e.symbolOf(r.Symbol), IncomeType: IncomeFunding, Income: float64(r.Quantity),
			Asset: e.quoteOf(r.Symbol), Time: parseTime(r.IntervalEndTime)})
	}
	return res, nil
}

// quoteOf returns the margin asset of a symbol id (the quote currency).
func (e *Backpack) quoteOf(id string) string {
	if m := e.MarketByID(id, marketTypeOf(id)); m != nil {
		return m.Quote
	}
	return "USDC"
}

// LoadArgsMarketOpt is LoadArgsMarket where an empty symbol means "all markets".
func (e *Backpack) LoadArgsMarketOpt(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, *errs.Error) {
	if symbol == "" {
		_, err := e.LoadMarkets(false, nil)
		return utils.SafeParams(params), nil, err
	}
	return e.LoadArgsMarket(symbol, params)
}
