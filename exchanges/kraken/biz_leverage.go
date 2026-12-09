package kraken

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// LoadLeverageBrackets builds the leverage brackets of the flexible futures from the margin schedule of the
// authenticated trading/instruments endpoint (needs the futures API key). A tier applies from its
// numNonContractUnits (quote value of the position); its max leverage is 1/initialMargin. The maintenance
// margin is assumed to be charged per slice of the position (tiered, like the other venues), which is
// not spelled out in the documentation.
func (e *Kraken) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	if !reload && e.HasBrackets() {
		return nil
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return err
	}
	rsp, err := requestTo[struct {
		Instruments []TradingInstrument `json:"instruments"`
	}](e, "LoadLeverageBrackets", MethodFutTradingInst, banexg.AccParams(params))
	if err != nil {
		return err
	}
	result := make(map[string]*banexg.SymbolLvgBrackets)
	for _, inst := range rsp.Instruments {
		if m := e.marketByID(inst.Symbol, banexg.MarketLinear); m != nil && len(inst.MarginLevels) > 0 {
			result[m.Symbol] = &banexg.SymbolLvgBrackets{Symbol: m.Symbol, Brackets: buildBrackets(inst.MarginLevels)}
		}
	}
	e.LeverageBracketsLock.Lock()
	e.LeverageBrackets = result
	e.LeverageBracketsLock.Unlock()
	return nil
}

// buildBrackets turns margin levels (ascending by lower limit) into brackets; Cum is the cumulated maintenance
// margin that makes `rate x notional - cum` equal to the sum over the slices.
func buildBrackets(levels []MarginLevel) []*banexg.LvgBracket {
	res := make([]*banexg.LvgBracket, len(levels))
	cum, prevRate := 0.0, 0.0
	for i, lv := range levels {
		floor, rate := float64(lv.NumNonContractUnits), float64(lv.MaintenanceMargin)
		cum += (rate - prevRate) * floor
		prevRate = rate
		capacity := math.MaxFloat64
		if i+1 < len(levels) {
			capacity = float64(levels[i+1].NumNonContractUnits)
		}
		lev := 0
		if lv.InitialMargin > 0 {
			lev = int(math.Round(1 / float64(lv.InitialMargin)))
		}
		res[i] = &banexg.LvgBracket{
			BaseLvgBracket: banexg.BaseLvgBracket{Bracket: i + 1, InitialLeverage: lev, MaintMarginRatio: rate, Cum: cum},
			Floor:          floor,
			Capacity:       capacity,
		}
	}
	return res
}

// bracketAt returns the bracket that covers notional (the last one above all tiers), nil when unknown.
func (e *Kraken) bracketAt(symbol string, notional float64) *banexg.LvgBracket {
	if err := e.LoadLeverageBrackets(false, nil); err != nil {
		return nil
	}
	info := e.CachedBrackets(symbol)
	if info == nil || len(info.Brackets) == 0 {
		return nil
	}
	for _, row := range info.Brackets {
		if notional < row.Capacity {
			return row
		}
	}
	return info.Brackets[len(info.Brackets)-1]
}

// GetLeverage returns the leverage cached by SetLeverage and position queries (0 when unknown) and the max leverage
// allowed at notional (0 when the brackets cannot be loaded).
func (e *Kraken) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	maxVal := 0.0
	if row := e.bracketAt(symbol, notional); row != nil {
		maxVal = float64(row.InitialLeverage)
	}
	return float64(e.CurLeverage(account, symbol)), maxVal
}

// CalcMaintMargin computes the maintenance margin of a notional value: rate x notional - cum.
func (e *Kraken) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	row := e.bracketAt(symbol, cost)
	if row == nil {
		return 0, errs.NewMsg(errs.CodeDataNotFound, "leverage bracket not found")
	}
	return math.Max(row.MaintMarginRatio*cost-row.Cum, 0), nil
}

func (e *Kraken) cacheLeverage(accName, symbol string, leverage int) {
	if leverage > 0 {
		e.SetCurLeverage(accName, symbol, float64(leverage))
	}
}

// SetLeverage sets the max leverage of a flexible futures contract through leveragepreferences. params marginMode
// is isolated (the position is isolated at that leverage) or cross (the cross position's initial margin is floored
// at 1/leverage); without it the mode already configured for the contract is kept, plain cross when there is none.
// Accounts without the cross max leverage setting get an error for cross (code 393): pass marginMode=isolated.
func (e *Kraken) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Linear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "only kraken futures support leverage: %s", symbol)
	}
	mode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	if mode == "" {
		if mode, err = e.leverageMode(args, market); err != nil {
			return nil, err
		}
	} else if mode, err = banexg.NormalizeMarginMode(mode); err != nil {
		return nil, err
	}
	args["symbol"], args["maxLeverage"], args["marginMode"] = market.ID, leverage, mode
	raw, err := e.RequestData("SetLeverage", MethodFutSetLevPref, args)
	if err != nil {
		return nil, err
	}
	e.cacheLeverage(e.GetAccName(args), market.Symbol, int(math.Round(leverage)))
	var res map[string]interface{}
	_ = utils.UnmarshalTo(raw, &res)
	return res, nil
}

// leverageMode reads the margin mode configured for the contract (cross when it has no preference).
func (e *Kraken) leverageMode(args map[string]interface{}, market *banexg.Market) (string, *errs.Error) {
	rsp, err := requestTo[struct {
		Preferences []FutLeveragePref `json:"leveragePreferences"`
	}](e, "SetLeverage", MethodFutLevPrefs, banexg.AccParams(args))
	if err != nil {
		return "", err
	}
	for _, p := range rsp.Preferences {
		if strings.EqualFold(p.Symbol, market.ID) {
			return banexg.NormalizeMarginMode(p.MarginMode)
		}
	}
	return banexg.MarginCross, nil
}
