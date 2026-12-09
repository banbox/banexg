package aster

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/exchanges/binance"
	"github.com/banbox/banexg/utils"
)

// Aster sends every number of leverageBrackets as a string, which binance's typed decoder rejects.
type bracketRsp struct {
	Symbol   string `json:"symbol"`
	Brackets []struct {
		Bracket          string `json:"bracket"`
		InitialLeverage  string `json:"initialLeverage"`
		NotionalCap      string `json:"notionalCap"`
		NotionalFloor    string `json:"notionalFloor"`
		MaintMarginRatio string `json:"maintMarginRatio"`
		Cum              string `json:"cum"`
	} `json:"brackets"`
}

// LoadLeverageBrackets loads the futures notional/leverage brackets of all symbols.
func (e *Aster) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	if !reload && e.HasBrackets() {
		return nil
	}
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return err
	}
	if marketType != banexg.MarketLinear {
		return errs.NewMsg(errs.CodeUnsupportMarket, "LoadLeverageBrackets support linear contracts only")
	}
	content, err := e.CallApi("LoadLeverageBrackets", binance.MethodFapiPrivateGetLeverageBracket, args)
	if err != nil {
		return err
	}
	var data []bracketRsp
	if err2 := json.Unmarshal([]byte(content), &data); err2 != nil {
		return errs.New(errs.CodeUnmarshalFail, err2)
	}
	res := make(map[string]*binance.SymbolLvgBrackets, len(data))
	for _, item := range data {
		symbol := e.MarketByID(item.Symbol, marketType).SymbolOrEmpty()
		if symbol == "" {
			continue
		}
		info := &binance.SymbolLvgBrackets{Symbol: symbol}
		for _, b := range item.Brackets {
			info.Brackets = append(info.Brackets, &binance.LvgBracket{
				BaseLvgBracket: binance.BaseLvgBracket{Bracket: int(utils.StrToFloat(b.Bracket)), InitialLeverage: int(utils.StrToFloat(b.InitialLeverage)),
					MaintMarginRatio: utils.StrToFloat(b.MaintMarginRatio), Cum: utils.StrToFloat(b.Cum)},
				Capacity: utils.StrToFloat(b.NotionalCap), Floor: utils.StrToFloat(b.NotionalFloor),
			})
		}
		res[symbol] = info
	}
	e.MergeBrackets(res)
	return nil
}

// loadBrackets fills the bracket cache with the string tolerant loader before binance's own (typed) one runs.
func (e *Aster) loadBrackets(params map[string]interface{}) *errs.Error {
	args := utils.SafeParams(params)
	args[banexg.ParamMarket] = banexg.MarketLinear
	return e.LoadLeverageBrackets(false, args)
}

func (e *Aster) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if err := e.loadBrackets(params); err != nil {
		return nil, err
	}
	return e.Binance.FetchPositions(symbols, params)
}

func (e *Aster) FetchPositionsRisk(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if err := e.loadBrackets(params); err != nil {
		return nil, err
	}
	return e.Binance.FetchPositionsRisk(symbols, params)
}

func (e *Aster) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if err := e.loadBrackets(params); err != nil {
		return nil, err
	}
	return e.Binance.FetchAccountPositions(symbols, params)
}
