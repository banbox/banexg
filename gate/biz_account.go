package gate

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// accParams returns request params that carry the account selector of args plus the given key/value pairs.
func accParams(args map[string]interface{}, kv ...interface{}) map[string]interface{} {
	res := map[string]interface{}{}
	if v, ok := args[banexg.ParamAccount]; ok {
		res[banexg.ParamAccount] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		res[kv[i].(string)] = kv[i+1]
	}
	return res
}

// FetchBalance returns spot balances, or the settle-currency futures account for linear/inverse markets.
func (e *Gate) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		if err = e.spotAcct(args); err != nil {
			return nil, err
		}
		if utils.PopMapVal(args, ParamAccountType, "") == SpotAcctUnified {
			acc, info, err := requestItem[UnifiedAccount](e, "FetchBalance", MethodUnifiedGetAccounts, args)
			if err != nil {
				return nil, err
			}
			res := parseUnifiedBalances(e, acc)
			res.Info = info
			return res, nil
		}
		items, _, err := requestList[SpotAccount](e, "FetchBalance", MethodSpotGetAccounts, args)
		if err != nil {
			return nil, err
		}
		return parseSpotBalances(e, items), nil
	}
	settle, err := settleOfType(marketType)
	if err != nil {
		return nil, err
	}
	args["settle"] = settle
	acc, info, err := requestItem[FutAccount](e, "FetchBalance", MethodFutGetAccounts, args)
	if err != nil {
		return nil, err
	}
	res := parseFutBalance(e, acc)
	res.Info = info
	return res, nil
}

func parseSpotBalances(e *Gate, items []*SpotAccount) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, it := range items {
		code := e.SafeCurrencyCode(it.Currency)
		res.Assets[code] = &banexg.Asset{Code: code, Free: float64(it.Available), Used: float64(it.Locked)}
	}
	return res.Init()
}

// parseUnifiedBalances reads /unified/accounts: per-currency available/frozen and borrowed (debt) amounts.
func parseUnifiedBalances(e *Gate, acc *UnifiedAccount) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for cur, it := range acc.Balances {
		code := e.SafeCurrencyCode(cur)
		res.Assets[code] = &banexg.Asset{Code: code, Free: float64(it.Available), Used: float64(it.Freeze), Debt: float64(it.Borrowed)}
	}
	return res.Init()
}

// parseFutBalance: Total is wallet balance plus unrealised pnl (account equity), Free the available margin.
func parseFutBalance(e *Gate, acc *FutAccount) *banexg.Balances {
	code := e.SafeCurrencyCode(strings.ToUpper(acc.Currency))
	upl := float64(acc.UnrealisedPnl)
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{code: {
		Code:  code,
		Free:  float64(acc.Available),
		Used:  float64(acc.PositionMargin + acc.OrderMargin),
		Total: float64(acc.Total) + upl,
		UPol:  upl,
	}}}
	return res.Init()
}

func (e *Gate) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *Gate) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

func (e *Gate) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	types, err := e.argsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for _, mt := range types {
		settle, err := settleOfType(mt)
		if err != nil {
			return nil, err
		}
		for offset := 0; ; offset += orderPageLimit {
			req := utils.SafeParams(args)
			req["settle"], req["holding"], req["limit"], req["offset"] = settle, true, orderPageLimit, offset
			items, infos, err := requestList[FutPosition](e, caller, MethodFutGetPositions, req)
			if err != nil {
				return nil, err
			}
			for i, it := range items {
				pos := parsePosition(e, it, infos[i], e.marketByID(it.Contract, mt))
				if _, ok := set[pos.Symbol]; (set == nil || ok) && pos.Contracts > 0 {
					res = append(res, pos)
				}
			}
			if len(items) < orderPageLimit {
				break
			}
		}
	}
	return res, nil
}

// parsePosition converts a REST position or futures.positions push (size 0 means the position was closed).
func parsePosition(e *Gate, p *FutPosition, info map[string]interface{}, market *banexg.Market) *banexg.Position {
	symbol, mul := p.Contract, sizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	hedged := strings.HasPrefix(p.Mode, "dual")
	side := banexg.PosSideLong
	if p.Mode == "dual_short" || !hedged && p.Size < 0 {
		side = banexg.PosSideShort
	}
	lev, cross := float64(p.Leverage), p.Leverage == 0
	if cross {
		lev = float64(p.CrossLeverageLimit)
	}
	mode := banexg.MarginIsolated
	if cross {
		mode = banexg.MarginCross
	}
	ts := int64(p.TimeMs)
	if ts == 0 {
		ts = int64(p.UpdateTime) * 1000
	}
	notional := float64(p.Value)
	if notional == 0 {
		notional = math.Abs(float64(p.Size)) * mul * float64(p.MarkPrice)
	}
	return &banexg.Position{
		Symbol:           symbol,
		TimeStamp:        ts,
		Isolated:         !cross,
		Hedged:           hedged,
		Side:             side,
		Contracts:        math.Abs(float64(p.Size)),
		ContractSize:     mul,
		EntryPrice:       float64(p.EntryPrice),
		MarkPrice:        float64(p.MarkPrice),
		Notional:         notional,
		Leverage:         int(math.Round(lev)),
		Collateral:       float64(p.Margin + p.UnrealisedPnl),
		InitialMargin:    float64(p.Margin),
		MaintMarginPct:   float64(p.MaintenanceRate),
		UnrealizedPnl:    float64(p.UnrealisedPnl),
		LiquidationPrice: float64(p.LiqPrice),
		MarginMode:       mode,
		Info:             info,
	}
}

// FetchIncomeHistory reads the futures account book (inType: pnl, fee, fund, dnw, refr, ...; empty for all).
func (e *Gate) FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, since, 0, params)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "gate income history supports futures only")
	}
	if inType != "" {
		args["type"] = inType
	}
	if market != nil {
		args["contract"] = market.ID
	}
	if limit <= 0 && since <= 0 {
		limit = 100
	}
	const pageSize = 1000
	args["limit"] = pageSize
	var res []*banexg.Income
	for offset := 0; ; offset += pageSize {
		args["offset"] = offset
		items, _, err := requestList[FutBill](e, "FetchIncomeHistory", MethodFutGetAccountBook, args)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			res = append(res, &banexg.Income{
				Symbol:     e.symbolOf(it.Contract, marketType),
				IncomeType: it.Type,
				Income:     float64(it.Change),
				Asset:      e.SafeCurrencyCode(strings.ToUpper(args["settle"].(string))),
				Info:       it.Text,
				Time:       secToMs(it.Time),
				TranID:     it.Id,
				TradeID:    it.TradeId,
			})
		}
		if len(items) < pageSize || limit > 0 && len(res) >= limit {
			break
		}
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}
