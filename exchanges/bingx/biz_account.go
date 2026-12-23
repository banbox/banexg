package bingx

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance returns spot balances, or the USDT/USDC perpetual futures wallet for linear markets.
func (e *BingX) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		bal, err := reqData[spotBalance](e, "FetchBalance", MethodSpotGetBalance, args)
		if err != nil {
			return nil, err
		}
		return parseSpotBalance(e, &bal), nil
	}
	items, infos, err := reqList[swapBalance](e, "FetchBalance", MethodLinGetBalance, "", args)
	if err != nil {
		return nil, err
	}
	res := parseSwapBalance(e, items)
	res.Info = banexg.InfoOf(map[string]interface{}{"data": infos})
	return res, nil
}

func parseSpotBalance(e *BingX, b *spotBalance) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, TimeStamp: e.MilliSeconds()}
	for _, it := range b.Balances {
		code := e.SafeCurrencyCode(it.Asset)
		ast := &banexg.Asset{Code: code, Free: float64(it.Free), Used: float64(it.Locked)}
		ast.Total = ast.Free + ast.Used
		if !ast.IsEmpty() {
			res.Assets[code] = ast
		}
	}
	return res.Init()
}

// parseSwapBalance: Total is the equity (wallet balance plus unrealized pnl, which UPol repeats), Free the
// available margin and Used the rest.
func parseSwapBalance(e *BingX, items []*swapBalance) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, TimeStamp: e.MilliSeconds()}
	for _, it := range items {
		code := e.SafeCurrencyCode(it.Asset)
		total := float64(it.Equity)
		if it.Equity == 0 {
			total = float64(it.Balance + it.Unrealized)
		}
		res.Assets[code] = (&banexg.Asset{
			Code:  code,
			Free:  float64(it.Available),
			Used:  float64(it.Used + it.Frozen),
			Total: total,
			UPol:  float64(it.Unrealized),
		}).UsedFromTotal()
	}
	return res.Init()
}

func (e *BingX) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions(symbols, params)
}

func (e *BingX) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions(symbols, params)
}

func (e *BingX) fetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(types, banexg.MarketLinear) {
		return nil, nil // spot has no positions
	}
	if len(symbols) == 1 { // the endpoint filters a single symbol; several are filtered locally
		m, err := e.GetMarket(symbols[0])
		if err != nil {
			return nil, err
		}
		args["symbol"] = m.ID
	}
	hedged, err := e.fetchHedged(args) // the account mode is authoritative and refreshes the cached one
	if err != nil {
		return nil, err
	}
	items, infos, err := reqList[position](e, "FetchPositions", MethodLinGetPositions, "", args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		if it.Amt == 0 {
			continue
		}
		pos := parsePosition(e, it, infos[i], hedged)
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func parsePosition(e *BingX, p *position, info *banexg.Info, hedged bool) *banexg.Position {
	side := banexg.PosSideLong
	if hedged && p.Side == "SHORT" || !hedged && p.Amt < 0 {
		side = banexg.PosSideShort
	}
	res := &banexg.Position{
		ID:               string(p.Id),
		Symbol:           e.SymbolByID(p.Symbol, banexg.MarketLinear),
		TimeStamp:        p.Updated,
		Isolated:         p.Isolated,
		Hedged:           hedged,
		Side:             side,
		Contracts:        math.Abs(float64(p.Amt)),
		ContractSize:     1,
		EntryPrice:       float64(p.AvgPrice),
		MarkPrice:        float64(p.MarkPrice),
		Notional:         math.Abs(float64(p.PosValue)),
		Leverage:         int(math.Round(float64(p.Leverage))),
		Collateral:       float64(p.InitMargin + p.Unrealized),
		InitialMargin:    float64(p.InitMargin),
		UnrealizedPnl:    float64(p.Unrealized),
		LiquidationPrice: float64(p.LiqPrice),
		MarginMode:       banexg.MarginCross,
		MarginRatio:      float64(p.RiskRate),
		Info:             info,
	}
	if p.Isolated {
		res.MarginMode = banexg.MarginIsolated
	}
	if res.Notional == 0 && res.MarkPrice > 0 {
		res.Notional = res.Contracts * res.MarkPrice
	}
	if p.InitMargin > 0 {
		res.Percentage = float64(p.Unrealized/p.InitMargin) * 100
	}
	return res
}

// isHedged returns whether the account trades in hedge (dual side) position mode; the answer is cached per
// account. Pass params positionSide to bypass the lookup.
func (e *BingX) isHedged(args map[string]interface{}) (bool, *errs.Error) {
	name := e.GetAccName(args)
	e.lockAcc.Lock()
	hedged, ok := e.hedged[name]
	e.lockAcc.Unlock()
	if ok {
		return hedged, nil
	}
	return e.fetchHedged(args)
}

// fetchHedged queries the position mode of the account and refreshes the cache.
func (e *BingX) fetchHedged(args map[string]interface{}) (bool, *errs.Error) {
	name := e.GetAccName(args)
	res, err := reqData[struct {
		Dual utils.Str `json:"dualSidePosition"`
	}](e, "FetchPositionMode", MethodLinGetPosMode, banexg.AccParams(args))
	if err != nil {
		return false, err
	}
	hedged := strings.EqualFold(string(res.Dual), "true")
	e.lockAcc.Lock()
	e.hedged[name] = hedged
	e.lockAcc.Unlock()
	return hedged, nil
}

// SetLeverage sets the leverage of a linear swap. params: ParamPositionSide (long/short/both); by default
// both sides of a hedge-mode account (or BOTH in one-way mode) are set.
func (e *BingX) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Linear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "bingx leverage needs a linear swap: %s", symbol)
	}
	sides := []string{strings.ToUpper(utils.PopMapVal(args, banexg.ParamPositionSide, ""))}
	if sides[0] == "" {
		hedged, err := e.isHedged(args)
		if err != nil {
			return nil, err
		}
		sides = []string{"BOTH"}
		if hedged {
			sides = []string{"LONG", "SHORT"}
		}
	}
	var res map[string]interface{}
	for _, side := range sides {
		body := banexg.AccParams(args, "symbol", market.ID, "side", side, "leverage", int64(math.Round(leverage)))
		if res, err = reqData[map[string]interface{}](e, "SetLeverage", MethodLinPostLeverage, body); err != nil {
			return nil, err
		}
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, leverage)
	return res, nil
}

// SetMarginMode switches a linear swap between cross and isolated margin (refused while positions or orders exist).
func (e *BingX) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Linear {
		return nil, banexg.ErrMarginModeUnsupported("bingx", "margin mode needs a linear swap")
	}
	marginType := "CROSSED"
	if mode == banexg.MarginIsolated {
		marginType = "ISOLATED"
	}
	body := banexg.AccParams(args, "symbol", market.ID, "marginType", marginType)
	return reqData[map[string]interface{}](e, "SetMarginMode", MethodLinPostMargin, body)
}

// positionModeCaps: the dual side (hedge) mode needs positionSide LONG/SHORT on every swap order; the switch is
// refused while positions or open orders exist (104103 / 104108 / 101479).
var positionModeCaps = banexg.PositionModeCaps{Hedge: true, SwitchNeedsFlat: true, SwitchNeedsNoOrders: true}

var (
	_ banexg.PositionModeFetcher = (*BingX)(nil)
	_ banexg.PositionModeSetter  = (*BingX)(nil)
)

// FetchPositionMode reads the position mode of the swap account (GET positionSide/dual).
func (e *BingX) FetchPositionMode(params map[string]interface{}) (string, *errs.Error) {
	hedged, err := e.fetchHedged(utils.SafeParams(params))
	if err != nil {
		return "", err
	}
	return banexg.PosModeFromBool(hedged), nil
}

// SetPositionMode switches the swap account between hedge (dual side) and one-way mode (POST positionSide/dual).
func (e *BingX) SetPositionMode(mode string, params map[string]interface{}) *errs.Error {
	mode, err := banexg.ParsePositionModeArg(mode)
	if err != nil {
		return err
	}
	args := utils.SafeParams(params)
	body := banexg.AccParams(args, "dualSidePosition", strconv.FormatBool(mode == banexg.PosModeHedge))
	if _, err = reqData[map[string]interface{}](e, "SetPositionMode", MethodLinPostPosMode, body); err != nil {
		return err
	}
	e.lockAcc.Lock()
	e.hedged[e.GetAccName(args)] = mode == banexg.PosModeHedge
	e.lockAcc.Unlock()
	return nil
}
