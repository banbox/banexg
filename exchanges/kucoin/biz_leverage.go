package kucoin

import (
	"math"
	"sort"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.MarginModeSetter = (*KuCoin)(nil)

// cachedLeverage returns the leverage last set through SetLeverage for the symbol, or defOrderLeverage.
func (e *KuCoin) cachedLeverage(accName, symbol string) float64 {
	if lev := e.CurLeverage(accName, symbol); lev > 0 {
		return float64(lev)
	}
	return defOrderLeverage
}

// contractCall resolves a perpetual market for position-level calls.
func (e *KuCoin) contractCall(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, *errs.Error) {
	if symbol == "" {
		return nil, nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, nil, err
	}
	if !market.Swap {
		return nil, nil, errs.NewMsg(errs.CodeUnsupportMarket, "only kucoin perpetual contracts support this call: %s", symbol)
	}
	args["symbol"] = market.ID
	return args, market, nil
}

// SetLeverage sets the cross margin leverage of a contract. KuCoin has no standalone isolated leverage
// call: isolated orders carry their leverage, taken from params "leverage" or the value set here.
func (e *KuCoin) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	args, market, err := e.contractCall(symbol, params)
	if err != nil {
		return nil, err
	}
	args["leverage"] = utils.FmtFloat(leverage)
	if _, err = e.RequestData("SetLeverage", MethodFutPostCrossLev, args); err != nil {
		return nil, err
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, leverage)
	return map[string]interface{}{"symbol": market.ID, "leverage": leverage}, nil
}

// SetMarginMode switches a contract between cross and isolated margin (needs no open position/orders).
func (e *KuCoin) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, _, err := e.contractCall(symbol, params)
	if err != nil {
		return nil, err
	}
	args["marginMode"] = map[string]string{banexg.MarginCross: "CROSS", banexg.MarginIsolated: "ISOLATED"}[mode]
	data, _, err := banexg.RequestItem[map[string]interface{}](e.Exchange, "SetMarginMode", MethodFutPostMargin, args)
	if err != nil {
		return nil, err
	}
	return *data, nil
}

// LoadLeverageBrackets is a no-op: KuCoin serves risk limit tiers per symbol, loaded lazily.
func (e *KuCoin) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	return nil
}

func (e *KuCoin) findOrLoadBracket(symbol string) *banexg.SymbolLvgBrackets {
	market, err := e.GetMarket(symbol)
	if err != nil || !market.Contract {
		return nil
	}
	info := e.CachedBrackets(market.ID)
	if info != nil {
		return info
	}
	tiers, _, err := banexg.RequestList[RiskLevel](e.Exchange, "LoadLeverageBrackets", MethodFutGetRiskLimit, map[string]interface{}{"symbol": market.ID})
	if err != nil || len(tiers) == 0 {
		return nil
	}
	info = buildBrackets(market.Symbol, tiers)
	e.MergeBrackets(map[string]*banexg.SymbolLvgBrackets{market.ID: info})
	return info
}

// buildBrackets converts risk limit levels: a level covers positions in (minRiskLimit, maxRiskLimit] at its
// maintenance margin rate. KuCoin publishes no deduction amount, so Cum is 0 (mm = notional * rate).
func buildBrackets(symbol string, tiers []*RiskLevel) *banexg.SymbolLvgBrackets {
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].Level < tiers[j].Level })
	brackets := make([]*banexg.LvgBracket, 0, len(tiers))
	for _, t := range tiers {
		brackets = append(brackets, &banexg.LvgBracket{
			BaseLvgBracket: banexg.BaseLvgBracket{
				Bracket:          int(t.Level),
				InitialLeverage:  int(math.Round(float64(t.MaxLeverage))),
				MaintMarginRatio: float64(t.MaintainMargin),
			},
			Floor:    float64(t.MinRiskLimit),
			Capacity: float64(t.MaxRiskLimit),
		})
	}
	return &banexg.SymbolLvgBrackets{Symbol: symbol, Brackets: brackets}
}

// GetLeverage returns the leverage cached by SetLeverage and the max leverage allowed at notional.
func (e *KuCoin) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	e.LoadMarkets(false, nil)
	maxVal := 0.0
	if row := e.findOrLoadBracket(symbol).BracketAt(notional); row != nil {
		maxVal = float64(row.InitialLeverage)
	}
	cur := float64(e.CurLeverage(account, symbol))
	return cur, maxVal
}

// CalcMaintMargin computes the maintenance margin of a notional value from its tier rate.
func (e *KuCoin) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	return e.findOrLoadBracket(symbol).MaintMargin(cost)
}
