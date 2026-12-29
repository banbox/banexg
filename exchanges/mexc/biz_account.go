package mexc

import (
	"math"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.ClientOrderCapability = (*MEXC)(nil)

// FetchBalance returns spot balances (free/locked), or the futures wallet of every settle currency
// for linear/inverse market types (Total is equity including unrealized PnL).
func (e *MEXC) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		acc, info, err := banexg.RequestItem[SpotAccount](e.Exchange, "FetchBalance", MethodSpotGetAccount, args)
		if err != nil {
			return nil, err
		}
		res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, Info: info}
		for _, b := range acc.Balances {
			code := e.SafeCurrencyCode(b.Asset)
			res.Assets[code] = &banexg.Asset{Code: code, Free: float64(b.Free), Used: float64(b.Locked)}
		}
		return res.Init(), nil
	}
	items, infos, err := requestRows[FutAsset](e, "FetchBalance", MethodFutGetAssets, args)
	if err != nil {
		return nil, err
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	if len(infos) > 0 {
		maps := make([]map[string]interface{}, len(infos))
		for i, inf := range infos {
			maps[i] = inf.Map()
		}
		res.Info = banexg.InfoOf(map[string]interface{}{"assets": maps})
	}
	for _, a := range items {
		code := e.SafeCurrencyCode(a.Currency)
		res.Assets[code] = (&banexg.Asset{Code: code, Free: float64(a.AvailableBalance),
			Used: float64(a.PositionMargin + a.FrozenBalance), Total: float64(a.Equity), UPol: float64(a.Unrealized)}).UsedFromTotal()
	}
	return res.Init(), nil
}

func (e *MEXC) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *MEXC) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

// fetchPositions lists open positions (one request returns every contract) filtered by symbols.
func (e *MEXC) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamContract)
	items, infos, err := requestRows[FutPosition](e, caller, MethodFutGetPositions, args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		for _, mt := range types {
			market := e.MarketByID(it.Symbol, mt)
			if market == nil {
				continue
			}
			if _, ok := set[market.Symbol]; set == nil || ok {
				if pos := parsePosition(it, infos[i], market); pos.Contracts > 0 {
					res = append(res, pos)
				}
			}
		}
	}
	return res, nil
}

func parsePosition(p *FutPosition, info *banexg.Info, market *banexg.Market) *banexg.Position {
	mul := banexg.SizeMul(market)
	side := banexg.PosSideLong
	if p.PositionType == FutPosShort {
		side = banexg.PosSideShort
	}
	mode := banexg.MarginCross
	if p.OpenType == FutOpenIsolated {
		mode = banexg.MarginIsolated
	}
	contracts := mulFloat(float64(p.HoldVol), mul) // base units (inverse: contracts)
	notional := contracts * float64(p.HoldAvgPrice)
	if market.Inverse {
		notional = contracts * market.ContractSize // USD value of the contracts
	}
	return &banexg.Position{
		ID:               string(p.PositionId),
		Symbol:           market.Symbol,
		TimeStamp:        int64(p.UpdateTime),
		Isolated:         p.OpenType == FutOpenIsolated,
		Side:             side,
		Contracts:        contracts,
		ContractSize:     mul,
		EntryPrice:       float64(p.HoldAvgPrice),
		Notional:         notional,
		Leverage:         int(math.Round(float64(p.Leverage))),
		Collateral:       float64(p.Im + p.UnRealizedPnl),
		InitialMargin:    float64(p.Im),
		UnrealizedPnl:    float64(p.UnRealizedPnl),
		LiquidationPrice: float64(p.LiquidatePrice),
		MarginMode:       mode,
		MarginRatio:      float64(p.MarginRatio),
		Info:             info,
	}
}

// SetLeverage sets the leverage of both position sides of a contract. Existing positions are addressed by
// positionId; otherwise the margin mode comes from params marginMode (default cross).
func (e *MEXC) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "only mexc perpetual contracts support SetLeverage: %s", symbol)
	}
	openType, err := futOpenType(utils.PopMapVal(args, banexg.ParamMarginMode, ""))
	if err != nil {
		return nil, err
	}
	posItems, _, err := requestRows[FutPosition](e, "SetLeverage", MethodFutGetPositions, banexg.AccParams(args, "symbol", market.ID))
	if err != nil {
		return nil, err
	}
	posIds := map[int]utils.Str{}
	for _, p := range posItems {
		posIds[p.PositionType] = p.PositionId
	}
	for _, posType := range []int{FutPosLong, FutPosShort} {
		req := banexg.AccParams(args, "leverage", int(math.Round(leverage)))
		if id, ok := posIds[posType]; ok {
			posId, _ := strconv.ParseInt(string(id), 10, 64)
			req["positionId"] = posId
		} else {
			req["symbol"], req["openType"], req["positionType"] = market.ID, openType, posType
		}
		if _, err = e.RequestData("SetLeverage", MethodFutPostLeverage, req); err != nil {
			return nil, err
		}
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, leverage)
	return map[string]interface{}{"symbol": market.Symbol, "leverage": int(math.Round(leverage))}, nil
}

// ParseClientOrderID parses the layout built by BuildClientOrderID:
// {hash(botName)6}{orderID12}{random4}.
func (*MEXC) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParseHashedClientOrderID(botName, clientID)
}

// BuildClientOrderID returns an alphanumeric client id (22 chars): 6 char namespace hash + 12 digit order id + 4 digit random.
func (*MEXC) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("", namespace, orderID, randomize)
}
