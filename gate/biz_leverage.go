package gate

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// isDualMode reports whether the futures account of settle is in hedge (dual) position mode.
func (e *Gate) isDualMode(args map[string]interface{}, settle string) (bool, *errs.Error) {
	acc, _, err := requestItem[FutAccount](e, "FetchBalance", MethodFutGetAccounts, accParams(args, "settle", settle))
	if err != nil {
		return false, err
	}
	return acc.PositionMode == PosModeDual || acc.InDualMode, nil
}

// firstMap returns the response object, or the first element when Gate answers with a list (hedge mode).
func firstMap(raw json.RawMessage) map[string]interface{} {
	var v interface{}
	_ = json.Unmarshal(raw, &v)
	if arr, ok := v.([]interface{}); ok && len(arr) > 0 {
		v = arr[0]
	}
	m, _ := v.(map[string]interface{})
	return m
}

// contractCall resolves a swap market, its settle and the hedge mode for position-level calls.
func (e *Gate) contractCall(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, bool, *errs.Error) {
	if symbol == "" {
		return nil, nil, false, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, nil, false, err
	}
	if !market.Swap {
		return nil, nil, false, errs.NewMsg(errs.CodeUnsupportMarket, "only gate perpetual contracts support this call: %s", symbol)
	}
	if args["settle"], err = settleOf(market); err != nil {
		return nil, nil, false, err
	}
	args["contract"] = market.ID
	dual, err := e.isDualMode(args, args["settle"].(string))
	return args, market, dual, err
}

// SetLeverage sets the leverage of a contract. Cross margin positions (Gate leverage 0 with
// cross_leverage_limit) are kept unless params marginMode says otherwise; without marginMode the
// margin mode of the current position is preserved.
func (e *Gate) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	args, market, dual, err := e.contractCall(symbol, params)
	if err != nil {
		return nil, err
	}
	mode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	if mode == "" {
		mode = e.currentMarginMode(args, dual)
	} else if mode, err = banexg.NormalizeMarginMode(mode); err != nil {
		return nil, err
	}
	if mode == banexg.MarginCross {
		args["leverage"], args["cross_leverage_limit"] = "0", fmtFloat(leverage)
	} else {
		args["leverage"] = fmtFloat(leverage)
	}
	method := MethodFutPostLeverage
	if dual {
		method = MethodFutPostDualLeverage
	}
	raw, err := request(e, "SetLeverage", method, args)
	if err != nil {
		return nil, err
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockLeverage != nil {
		acc.LockLeverage.Lock()
		acc.Leverages[market.Symbol] = int(math.Round(leverage))
		acc.LockLeverage.Unlock()
	}
	return firstMap(raw), nil
}

// currentMarginMode reads the margin mode of the contract's position (cross when unknown).
func (e *Gate) currentMarginMode(args map[string]interface{}, dual bool) string {
	method := MethodFutGetPosition
	if dual {
		method = MethodFutGetDualPosition
	}
	raw, err := request(e, "SetLeverage", method, accParams(args, "settle", args["settle"], "contract", args["contract"]))
	if err == nil {
		if m := firstMap(raw); m != nil {
			if lev, ok := m["leverage"]; ok && lev != "0" && lev != float64(0) {
				return banexg.MarginIsolated
			}
		}
	}
	return banexg.MarginCross
}

// SetMarginMode switches a contract between cross and isolated margin (needs no open position/orders).
func (e *Gate) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, _, dual, err := e.contractCall(symbol, params)
	if err != nil {
		return nil, err
	}
	args["mode"] = strings.ToUpper(mode)
	method := MethodFutPostCrossMode
	if dual {
		method = MethodFutPostDualCross
	}
	raw, err := request(e, "SetMarginMode", method, args)
	if err != nil {
		return nil, err
	}
	return firstMap(raw), nil
}

const tierPageContracts = 100

// LoadLeverageBrackets loads the risk limit tiers of all linear and inverse contracts.
func (e *Gate) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	e.LeverageBracketsLock.Lock()
	loaded := len(e.LeverageBrackets) > 0
	e.LeverageBracketsLock.Unlock()
	if loaded && !reload {
		return nil
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return err
	}
	result := make(map[string]*banexg.SymbolLvgBrackets)
	for _, mt := range []string{banexg.MarketLinear, banexg.MarketInverse} {
		settle, _ := settleOfType(mt)
		for offset := 0; ; offset += tierPageContracts { // a page holds all tiers of up to 100 contracts
			tiers, _, err := requestList[RiskTier](e, "LoadLeverageBrackets", MethodFutGetRiskTiers,
				accParams(params, "settle", settle, "limit", tierPageContracts, "offset", offset))
			if err != nil {
				return err
			}
			buildBrackets(e, tiers, mt, result)
			contracts := map[string]bool{}
			for _, t := range tiers {
				contracts[t.Contract] = true
			}
			if len(contracts) < tierPageContracts {
				break
			}
		}
	}
	e.LeverageBracketsLock.Lock()
	e.LeverageBrackets = result
	e.LeverageBracketsLock.Unlock()
	return nil
}

// buildBrackets groups tiers by contract; a tier covers positions from the previous risk limit up to its own.
func buildBrackets(e *Gate, tiers []*RiskTier, marketType string, out map[string]*banexg.SymbolLvgBrackets) {
	for _, t := range tiers {
		symbol := e.symbolOf(t.Contract, marketType)
		item := out[symbol]
		if item == nil {
			item = &banexg.SymbolLvgBrackets{Symbol: symbol}
			out[symbol] = item
		}
		floor := 0.0
		if n := len(item.Brackets); n > 0 {
			floor = item.Brackets[n-1].Capacity
		}
		item.Brackets = append(item.Brackets, &banexg.LvgBracket{
			BaseLvgBracket: banexg.BaseLvgBracket{
				Bracket:          int(t.Tier),
				InitialLeverage:  int(math.Round(float64(t.LeverageMax))),
				MaintMarginRatio: float64(t.MaintenanceRate),
				Cum:              float64(t.Deduction),
			},
			Floor:    floor,
			Capacity: float64(t.RiskLimit),
		})
	}
}

func (e *Gate) brackets(symbol string) *banexg.SymbolLvgBrackets {
	if err := e.LoadLeverageBrackets(false, nil); err != nil {
		return nil
	}
	e.LeverageBracketsLock.Lock()
	defer e.LeverageBracketsLock.Unlock()
	return e.LeverageBrackets[symbol]
}

// GetLeverage returns the cached current leverage and the max leverage allowed at notional.
func (e *Gate) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	maxVal := 0.0
	if info := e.brackets(symbol); info != nil {
		for _, row := range info.Brackets {
			maxVal = float64(row.InitialLeverage)
			if notional <= row.Capacity {
				break
			}
		}
	}
	if account == "" {
		account = e.DefAccName
	}
	cur := 0.0
	if acc, ok := e.Accounts[account]; ok && acc != nil && acc.LockLeverage != nil {
		acc.LockLeverage.Lock()
		cur = float64(acc.Leverages[symbol])
		acc.LockLeverage.Unlock()
	}
	return cur, maxVal
}

// CalcMaintMargin computes the maintenance margin of a notional value: rate * notional - deduction.
func (e *Gate) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	info := e.brackets(symbol)
	if info == nil || len(info.Brackets) == 0 {
		return 0, errs.NewMsg(errs.CodeDataNotFound, "leverage bracket not found")
	}
	for _, row := range info.Brackets {
		if cost <= row.Capacity || row == info.Brackets[len(info.Brackets)-1] {
			return math.Max(row.MaintMarginRatio*cost-row.Cum, 0), nil
		}
	}
	return 0, nil
}
