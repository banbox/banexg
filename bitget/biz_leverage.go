package bitget

import (
	"math"
	"sort"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Bitget) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol required for SetLeverage")
	}
	accName := e.GetAccName(params)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, errs.NewMsg(errs.CodeNotSupport, "SetLeverage only supports contract markets")
	}
	e.setContractArgs(args, market)
	args["leverage"] = fmtFloat(leverage)
	// isolated hedge positions keep one leverage per side
	if posSide := utils.PopMapVal(args, banexg.ParamPositionSide, ""); posSide != "" {
		args["holdSide"] = posSide
	}
	res, err := request[map[string]interface{}](e, MethodMixPostSetLeverage, args)
	if err != nil {
		return nil, err
	}
	if acc, ok := e.Accounts[accName]; ok && acc != nil && acc.LockLeverage != nil {
		acc.LockLeverage.Lock()
		acc.Leverages[market.Symbol] = int(math.Round(leverage))
		acc.LockLeverage.Unlock()
	}
	return res, nil
}

// LoadLeverageBrackets is a no-op: Bitget only serves the tiers per symbol, they are loaded lazily.
func (e *Bitget) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	return nil
}

func (e *Bitget) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	e.LoadMarkets(false, nil)
	maxVal := 0.0
	if info := e.findOrLoadLvgBracket(symbol); info != nil {
		for _, row := range info.Brackets {
			if notional < row.Floor {
				break
			}
			maxVal = float64(row.InitialLeverage)
			if row.Capacity > 0 && notional <= row.Capacity {
				break
			}
		}
	}
	if account == "" {
		account = e.DefAccName
	}
	acc, ok := e.Accounts[account]
	if !ok || acc == nil || acc.LockLeverage == nil {
		return 0, maxVal
	}
	acc.LockLeverage.Lock()
	curLev := float64(acc.Leverages[symbol])
	acc.LockLeverage.Unlock()
	if curLev == 0 {
		if market, err := e.GetMarket(symbol); err == nil && market.Contract {
			if lev := e.fetchCurrentLeverage(market, account); lev > 0 {
				curLev = lev
				acc.LockLeverage.Lock()
				acc.Leverages[symbol] = int(math.Round(lev))
				acc.LockLeverage.Unlock()
			}
		}
	}
	return curLev, maxVal
}

// fetchCurrentLeverage reads the leverage of the symbol from the account (0 when unavailable).
func (e *Bitget) fetchCurrentLeverage(market *banexg.Market, account string) float64 {
	args := map[string]interface{}{banexg.ParamAccount: account}
	e.setContractArgs(args, market)
	acc, err := request[MixAccount](e, MethodMixGetAccount, args)
	if err != nil {
		return 0
	}
	if acc.MarginMode == "isolated" {
		return math.Max(parseFloat(acc.IsolatedLongLever), parseFloat(acc.IsolatedShortLever))
	}
	return parseFloat(acc.CrossedMarginLeverage)
}

func (e *Bitget) findOrLoadLvgBracket(symbol string) *banexg.SymbolLvgBrackets {
	market, err := e.GetMarket(symbol)
	if err != nil || !market.Contract {
		return nil
	}
	e.LeverageBracketsLock.Lock()
	info := e.LeverageBrackets[market.ID]
	e.LeverageBracketsLock.Unlock()
	if info != nil {
		return info
	}
	data, err := request[any](e, MethodMixGetPositionLever, map[string]interface{}{
		"symbol": market.ID, "productType": productTypeOf(market),
	})
	if err != nil {
		return nil
	}
	tiers, _, err := decodeItems[LeverTier](data)
	if err != nil || len(tiers) == 0 {
		return nil
	}
	info = buildLeverageBrackets(market.ID, tiers)
	e.LeverageBracketsLock.Lock()
	if e.LeverageBrackets == nil {
		e.LeverageBrackets = make(map[string]*banexg.SymbolLvgBrackets)
	}
	e.LeverageBrackets[market.ID] = info
	e.LeverageBracketsLock.Unlock()
	return info
}

// buildLeverageBrackets converts tiers into brackets. cum is the maintenance amount that keeps the
// maintenance margin continuous between tiers: mm = notional*rate - cum.
func buildLeverageBrackets(id string, tiers []LeverTier) *banexg.SymbolLvgBrackets {
	sort.Slice(tiers, func(i, j int) bool { return parseFloat(tiers[i].StartUnit) < parseFloat(tiers[j].StartUnit) })
	brackets := make([]*banexg.LvgBracket, 0, len(tiers))
	cum, prevRate := 0.0, 0.0
	for i, tier := range tiers {
		floor, rate := parseFloat(tier.StartUnit), parseFloat(tier.KeepMarginRate)
		if i > 0 {
			cum += floor * (rate - prevRate)
		}
		prevRate = rate
		level, _ := strconv.Atoi(tier.Level)
		brackets = append(brackets, &banexg.LvgBracket{
			BaseLvgBracket: banexg.BaseLvgBracket{
				Bracket: level, InitialLeverage: int(math.Round(parseFloat(tier.Leverage))),
				MaintMarginRatio: rate, Cum: cum,
			},
			Floor: floor, Capacity: parseFloat(tier.EndUnit),
		})
	}
	return &banexg.SymbolLvgBrackets{Symbol: id, Brackets: brackets}
}

func (e *Bitget) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	info := e.findOrLoadLvgBracket(symbol)
	if info == nil || len(info.Brackets) == 0 {
		return 0, errs.NewMsg(errs.CodeDataNotFound, "leverage bracket not found")
	}
	maintMargin := float64(-1)
	for _, row := range info.Brackets {
		if cost < row.Floor {
			break
		}
		maintMargin = row.MaintMarginRatio*cost - row.Cum
		if row.Capacity > 0 && cost <= row.Capacity {
			break
		}
	}
	if maintMargin < 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "cost invalid")
	}
	return maintMargin, nil
}
