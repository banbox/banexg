package kucoin

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// spotTradeTypes are the account types holding spot trading funds: the classic trade account and the HF
// (high frequency) account that the HF order endpoints used by this package trade from.
var spotTradeTypes = map[string]bool{"trade": true, "trade_hf": true}

// FetchBalance returns spot trading balances (trade + trade_hf accounts summed per currency), or the futures
// accounts: params currency picks one settle currency, otherwise USDT and USDC (linear) or XBT (inverse).
func (e *KuCoin) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		items, infos, err := banexg.RequestList[SpotAccount](e.Exchange, "FetchBalance", MethodSpotGetAccounts, banexg.AccParams(args))
		if err != nil {
			return nil, err
		}
		res := parseSpotBalances(e, items)
		accs := make([]interface{}, len(infos))
		for i, info := range infos {
			accs[i] = info.Map()
		}
		res.Info = banexg.InfoOf(map[string]interface{}{"accounts": accs})
		return res, nil
	}
	currencies := []string{"USDT", "USDC"}
	if marketType == banexg.MarketInverse {
		currencies = []string{"XBT"}
	}
	if cur := utils.PopMapVal(args, banexg.ParamCurrency, ""); cur != "" {
		currencies = []string{cur}
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	infoMap := map[string]interface{}{}
	for _, cur := range currencies {
		acc, info, err := banexg.RequestItem[FutAccount](e.Exchange, "FetchBalance", MethodFutGetAccount, banexg.AccParams(args, "currency", cur))
		if err != nil {
			return nil, err
		}
		code := e.SafeCurrencyCode(strings.ToUpper(acc.Currency))
		upl := float64(acc.UnrealisedPNL)
		res.Assets[code] = (&banexg.Asset{
			Code:  code,
			Free:  float64(acc.AvailableBalance),
			Used:  float64(acc.PositionMargin + acc.OrderMargin + acc.FrozenFunds),
			Total: float64(acc.AccountEquity),
			UPol:  upl,
		}).UsedFromTotal()
		infoMap[code] = info.Map()
	}
	res.Info = banexg.InfoOf(infoMap)
	return res.Init(), nil
}

func parseSpotBalances(e *KuCoin, items []*SpotAccount) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, it := range items {
		if !spotTradeTypes[it.Type] {
			continue
		}
		code := e.SafeCurrencyCode(it.Currency)
		a := res.Assets[code]
		if a == nil {
			a = &banexg.Asset{Code: code}
			res.Assets[code] = a
		}
		a.Free += float64(it.Available)
		a.Used += float64(it.Holds)
		a.Total += float64(it.Balance)
	}
	return res.Init()
}

func (e *KuCoin) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *KuCoin) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

func (e *KuCoin) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamSettleCoins)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	items, infos, err := banexg.RequestList[FutPosition](e.Exchange, caller, MethodFutGetPositions, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		market := e.futMarket(it.Symbol)
		if market == nil || it.CurrentQty == 0 || !contains(types, market.Type) {
			continue
		}
		if _, ok := set[market.Symbol]; set == nil || ok {
			res = append(res, parsePosition(it, infos[i], market))
		}
	}
	return res, nil
}

func contains(arr []string, v string) bool {
	for _, a := range arr {
		if a == v {
			return true
		}
	}
	return false
}

// parsePosition converts a REST position or a position push (one-way mode: the sign of currentQty is the side).
func parsePosition(p *FutPosition, info *banexg.Info, market *banexg.Market) *banexg.Position {
	side := banexg.PosSideLong
	if p.CurrentQty < 0 {
		side = banexg.PosSideShort
	}
	mode := banexg.MarginIsolated
	if p.CrossMode || p.MarginMode == "CROSS" {
		mode = banexg.MarginCross
	}
	lev := float64(p.Leverage)
	if lev <= 0 {
		lev = float64(p.RealLeverage)
	}
	ts := int64(p.CurrentTimestamp)
	return &banexg.Position{
		ID:               p.Id,
		Symbol:           market.Symbol,
		TimeStamp:        ts,
		Isolated:         mode == banexg.MarginIsolated,
		Side:             side,
		Contracts:        math.Abs(float64(p.CurrentQty)) * banexg.SizeMul(market),
		ContractSize:     banexg.SizeMul(market),
		EntryPrice:       float64(p.AvgEntryPrice),
		MarkPrice:        float64(p.MarkPrice),
		Notional:         math.Abs(float64(p.MarkValue)),
		Leverage:         int(lev + 0.5),
		Collateral:       float64(p.PosInit + p.UnrealisedPnl),
		InitialMargin:    float64(p.PosInit),
		MaintMargin:      float64(p.PosMaint),
		MaintMarginPct:   float64(p.MaintMarginReq),
		UnrealizedPnl:    float64(p.UnrealisedPnl),
		LiquidationPrice: float64(p.LiquidationPrice),
		MarginMode:       mode,
		Percentage:       float64(p.UnrealisedPnlPcnt) * 100,
		Info:             info,
	}
}
