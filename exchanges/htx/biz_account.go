package htx

import (
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance returns spot balances, or the cross/isolated USDT futures account for linear markets.
func (e *HTX) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		accId, err := e.spotAccID(args)
		if err != nil {
			return nil, err
		}
		args["account-id"] = accId
		bal, err := reqData[spotBalance](e, "FetchBalance", MethodSpotGetBalance, args)
		if err != nil {
			return nil, err
		}
		return parseSpotBalance(e, &bal), nil
	}
	if marketType == banexg.MarketInverse {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "htx balance of coin-margined swaps is not implemented")
	}
	bal, err := reqData[linBalance](e, "FetchBalance", MethodLinGetBalance, args)
	if err != nil {
		return nil, err
	}
	return parseLinBalance(e, &bal), nil
}

func parseSpotBalance(e *HTX, b *spotBalance) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, it := range b.List {
		code := e.SafeCurrencyCode(strings.ToUpper(it.Currency))
		ast := res.Assets[code]
		if ast == nil {
			ast = &banexg.Asset{Code: code}
			res.Assets[code] = ast
		}
		switch it.Type {
		case "trade":
			ast.Free += float64(it.Balance)
		case "frozen":
			ast.Used += float64(it.Balance)
		}
	}
	for code, ast := range res.Assets {
		if ast.IsEmpty() {
			delete(res.Assets, code)
		}
	}
	return res.Init()
}

// parseLinBalance: Total is the cross plus isolated equity, Free the cross available margin.
func parseLinBalance(e *HTX, b *linBalance) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, d := range b.Details {
		code := e.SafeCurrencyCode(strings.ToUpper(d.Currency))
		total := float64(d.Equity + d.IsoEquity)
		res.Assets[code] = &banexg.Asset{
			Code:  code,
			Free:  float64(d.Available),
			Used:  math.Max(0, total-float64(d.Available)),
			Total: total,
			UPol:  float64(d.ProfitUn + d.IsoProfit),
		}
		res.TimeStamp = max(res.TimeStamp, int64(d.Updated))
	}
	return res.Init()
}

func (e *HTX) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions(symbols, params)
}

func (e *HTX) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions(symbols, params)
}

func (e *HTX) fetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	if slices.Contains(types, banexg.MarketInverse) && !slices.Contains(types, banexg.MarketLinear) {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "htx positions of coin-margined swaps are not implemented")
	}
	if !slices.Contains(types, banexg.MarketLinear) {
		return nil, nil // spot has no positions
	}
	if len(symbols) == 1 { // the filter only supports one contract; several are filtered locally
		m, err := e.GetMarket(symbols[0])
		if err != nil {
			return nil, err
		}
		args["contract_code"] = m.ID
	}
	items, infos, err := reqList[linPosition](e, "FetchPositions", MethodLinGetPositions, args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		if it.Volume == 0 {
			continue
		}
		pos := parsePosition(e, it, infos[i])
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func parsePosition(e *HTX, p *linPosition, info *banexg.Info) *banexg.Position {
	market := e.MarketByID(p.Code, banexg.MarketLinear)
	symbol, mul := p.Code, banexg.SizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	hedged := p.PosSide != "" && p.PosSide != banexg.PosSideBoth
	side := banexg.PosSideShort
	if p.PosSide == banexg.PosSideLong || !hedged && p.Direction == banexg.OdSideBuy {
		side = banexg.PosSideLong
	}
	isolated := p.MarginMode == banexg.MarginIsolated
	mark := float64(p.MarkPrice)
	if mark == 0 {
		mark = float64(p.LastPrice)
	}
	ts := int64(p.Updated)
	if ts == 0 {
		ts = int64(p.Created)
	}
	return &banexg.Position{
		Symbol:           symbol,
		TimeStamp:        ts,
		Isolated:         isolated,
		Hedged:           hedged,
		Side:             side,
		Contracts:        float64(p.Volume) * mul,
		ContractSize:     mul,
		EntryPrice:       float64(p.OpenPrice),
		MarkPrice:        mark,
		Notional:         float64(p.Volume) * mul * mark,
		Leverage:         int(math.Round(float64(p.Lever))),
		Collateral:       float64(p.Margin + p.ProfitUn),
		InitialMargin:    float64(p.Margin),
		MaintMargin:      float64(p.MaintMar),
		UnrealizedPnl:    float64(p.ProfitUn),
		LiquidationPrice: float64(p.LiqPrice),
		MarginMode:       p.MarginMode,
		MarginRatio:      float64(p.MarginRate),
		Percentage:       float64(p.ProfitRate) * 100,
		Info:             info,
	}
}

// SetLeverage sets the leverage of a linear swap. params: ParamMarginMode (default cross), ParamPositionSide
// (long/short for isolated hedge-mode positions).
func (e *HTX) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Linear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "htx leverage needs a linear swap: %s", symbol)
	}
	mode := utils.PopMapVal(args, banexg.ParamMarginMode, banexg.MarginCross)
	if mode, err = banexg.NormalizeMarginMode(mode); err != nil {
		return nil, err
	}
	body := banexg.AccParams(args, "contract_code", market.ID, "margin_mode", mode, "lever_rate", utils.FmtFloat(leverage))
	if side := utils.PopMapVal(args, banexg.ParamPositionSide, ""); side != "" {
		body["position_side"] = side
	}
	res, err := reqData[map[string]interface{}](e, "SetLeverage", MethodLinPostLeverage, body)
	if err != nil {
		return nil, err
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, leverage)
	return res, nil
}
