package banexg

import (
	"slices"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Exchange) GetCurMarkets() MarketMap {
	result := make(MarketMap)
	fltFut := e.IsContract(e.MarketType)
	isSwap := e.ContractType == MarketSwap
	e.MarketsLock.Lock()
	for key, mar := range e.Markets {
		if !mar.Active || mar.Type != e.MarketType {
			continue
		}
		if fltFut && isSwap && !mar.Swap {
			continue
		}
		result[key] = mar
	}
	e.MarketsLock.Unlock()
	return result
}

func (e *Exchange) GetMarketBy(symbol string) (*Market, bool) {
	var mar *Market
	var ok bool
	e.MarketsLock.Lock()
	if len(e.Markets) > 0 {
		mar, ok = e.Markets[symbol]
	}
	e.MarketsLock.Unlock()
	return mar, ok
}

// GetMarket resolves a symbol (or exchange id) under the current MarketType, loading the markets first when needed.
func (e *Exchange) GetMarket(symbol string) (*Market, *errs.Error) {
	// not while a load is running: a venue's FetchMarkets may look markets up and must not wait for itself
	if e.GetMarkets() == nil && e.FetchMarkets != nil && !e.marketsLoading.Load() {
		if _, err := e.LoadMarkets(false, nil); err != nil {
			return nil, err
		}
	}
	return e.getMarketIn(symbol, e.MarketType)
}

// GetMarketID is the exchange id of GetMarket(symbol).
func (e *Exchange) GetMarketID(symbol string) (string, *errs.Error) {
	market, err := e.GetMarket(symbol)
	if err != nil {
		return "", err
	}
	return market.ID, nil
}

// getMarketIn resolves symbol under the given market type without touching the instance's MarketType.
func (e *Exchange) getMarketIn(symbol, marketType string) (*Market, *errs.Error) {
	if e.GetMarkets() == nil {
		return nil, errs.NewMsg(errs.CodeMarketNotLoad, "markets not loaded")
	}
	if mar, ok := e.GetMarketBy(symbol); ok {
		if mar.Spot && e.IsContract(marketType) {
			// 当前是合约模式，返回合约的Market
			settle := mar.Quote
			if marketType == MarketInverse {
				settle = mar.Base
			}
			if mar, ok = e.GetMarketBy(symbol + ":" + settle); ok {
				return mar, nil
			}
		} else {
			return mar, nil
		}
	} else if market := e.marketByID(symbol, marketType); market != nil {
		return market, nil
	}
	return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no market found: %v - %v - %v",
		e.ExgInfo.Name, e.ExgInfo.MarketType, symbol)
}

func (e *Exchange) MapMarket(exgSID string, year int) (*Market, *errs.Error) {
	if mar := e.MarketByID(exgSID, ""); mar != nil {
		return mar, nil
	}
	return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no market found: %v - %v - %v",
		e.ExgInfo.Name, e.ExgInfo.MarketType, exgSID)
}

// MarketByID returns the market of an exchange id among the loaded markets, nil when unknown. marketType picks one
// when the id exists in several; "" prefers the current MarketType and accepts any.
func (e *Exchange) MarketByID(marketID, marketType string) *Market {
	if marketType != "" {
		return e.marketByID(marketID, marketType)
	}
	if m := e.marketByID(marketID, e.MarketType); m != nil {
		return m
	}
	e.MarketsByIdLock.Lock()
	defer e.MarketsByIdLock.Unlock()
	if list := e.MarketsById[marketID]; len(list) > 0 {
		return list[0]
	}
	return nil
}

func (e *Exchange) marketByID(marketID, marketType string) *Market {
	e.MarketsByIdLock.Lock()
	mars := e.MarketsById[marketID]
	e.MarketsByIdLock.Unlock()
	// 这里不能判断有一个时直接返回，有可能市场不一致：bybit现货市场信息不含SEC，但现货tickers含SEC
	for _, mar := range mars {
		if mar.Type == marketType {
			return mar
		} else if mar.Margin && marketType == MarketMargin {
			mar2 := *mar
			mar2.Type = MarketMargin
			return &mar2
		}
	}
	return nil
}

// SymbolByID is the symbol of MarketByID; an unknown id is returned as is.
func (e *Exchange) SymbolByID(marketID, marketType string) string {
	if m := e.MarketByID(marketID, marketType); m != nil {
		return m.Symbol
	}
	return marketID
}

/*
CheckSymbols
split valid and invalid symbols
*/
func (e *Exchange) CheckSymbols(symbols ...string) ([]string, []string) {
	var items = make(map[string]struct{})
	for _, symbol := range symbols {
		items[symbol] = struct{}{}
	}
	e.MarketsLock.Lock()
	var valids = make([]string, 0, len(symbols))
	var fails = make([]string, 0, len(symbols)/5)
	for symbol := range items {
		if _, ok := e.Markets[symbol]; ok {
			valids = append(valids, symbol)
		} else {
			fails = append(fails, symbol)
		}
	}
	e.MarketsLock.Unlock()
	return valids, fails
}

/*
***************************  Common Functions  ******************************
 */

func (e *Exchange) IsContract(marketType string) bool {
	if marketType == "" {
		marketType = e.MarketType
	}
	return marketType == MarketFuture || marketType == MarketSwap ||
		marketType == MarketLinear || marketType == MarketInverse
}

func (e *Exchange) GetArgsMarketType(args map[string]interface{}, symbol string) (string, string) {
	marketType := utils.PopMapVal(args, ParamMarket, "")
	contractType := utils.PopMapVal(args, ParamContract, "")
	if marketType == "" {
		marketType = e.MarketType
		if contractType == "" {
			contractType = e.ContractType
		}
		if symbol != "" {
			market, err := e.GetMarket(symbol)
			if err == nil {
				marketType = market.Type
			}
		}
	}
	return marketType, contractType
}

/*
GetArgsMarket
从symbol和args中的market+inverse得到对应的Market对象
*/
func (e *Exchange) GetArgsMarket(symbol string, args map[string]interface{}) (*Market, *errs.Error) {
	marketType := utils.PopMapVal(args, ParamMarket, "")
	utils.PopMapVal(args, ParamContract, "")
	if marketType == "" {
		return e.GetMarket(symbol)
	}
	market, err := e.getMarketIn(symbol, marketType)
	if marketType == MarketMargin && err == nil {
		//market.Type无法区分margin，这里复制并设置为margin
		market2 := *market
		market2.Type = MarketMargin
		return &market2, err
	}
	return market, err
}

/*
LoadArgsMarket
LoadMarkets && GetArgsMarket
*/
func (e *Exchange) LoadArgsMarket(symbol string, params map[string]interface{}) (map[string]interface{}, *Market, *errs.Error) {
	var args = utils.SafeParams(params)
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return args, nil, err
	}
	market, err := e.GetArgsMarket(symbol, args)
	if err != nil {
		return args, nil, err
	}
	return args, market, err
}

func (e *Exchange) LoadArgsMarketType(args map[string]interface{}, symbols ...string) (string, string, *errs.Error) {
	firstSymbol := ""
	if len(symbols) > 0 {
		firstSymbol = symbols[0]
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return "", "", err
	}
	marketType, contractType := e.GetArgsMarketType(args, firstSymbol)
	return marketType, contractType, nil
}

func (e *Exchange) SetMarketType(marketType, contractType string) *errs.Error {
	if marketType != "" {
		if _, ok := AllMarketTypes[marketType]; !ok {
			return errs.NewMsg(errs.CodeParamInvalid, "invalid market type: %s", marketType)
		}
		e.MarketType = marketType
	}
	if contractType != "" {
		if _, ok := AllContractTypes[contractType]; !ok {
			return errs.NewMsg(errs.CodeParamInvalid, "invalid contract type: %s", contractType)
		}
		e.ContractType = contractType
	}
	return nil
}

// ArgsMarketTypes returns the market types a multi-symbol query must cover: the explicit/default market type
// when no symbols are given, otherwise the distinct types of the symbols in first-seen order.
func (e *Exchange) ArgsMarketTypes(args map[string]interface{}, symbols []string) ([]string, *errs.Error) {
	explicit := utils.GetMapVal(args, ParamMarket, "") // LoadArgsMarketType pops it; symbols must resolve under it
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	if len(symbols) == 0 {
		return []string{marketType}, nil
	}
	var types []string
	seen := map[string]bool{}
	for _, sym := range symbols {
		m, err := e.GetArgsMarket(sym, map[string]interface{}{ParamMarket: explicit})
		if err != nil {
			return nil, err
		}
		if !seen[m.Type] {
			seen[m.Type] = true
			types = append(types, m.Type)
		}
	}
	return types, nil
}

func IsContract(marketType string) bool {
	return marketType == MarketFuture || marketType == MarketSwap ||
		marketType == MarketLinear || marketType == MarketInverse
}

// FilterByMarketType drops the rows of a bulk answer whose symbol is not a loaded market of marketType ("" = any
// type): venues mix delisted, pre-listing and other-type instruments into such lists, which have no unified symbol.
func FilterByMarketType[T any](e *Exchange, rows []T, marketType string, symbol func(T) string) []T {
	e.MarketsLock.Lock()
	defer e.MarketsLock.Unlock()
	return slices.DeleteFunc(rows, func(row T) bool {
		m := e.Markets[symbol(row)]
		return m == nil || marketType != "" && m.Type != marketType && !(marketType == MarketMargin && m.Margin)
	})
}
