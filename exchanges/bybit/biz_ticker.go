package bybit

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Bybit) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	tickers, symbolSet, err := e.fetchTickersWithArgs("FetchTickers", symbols, params)
	if err != nil {
		return nil, err
	}
	if symbolSet == nil {
		return tickers, nil
	}
	return banexg.FilterTickers(tickers, symbolSet), nil
}

func (e *Bybit) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	var items []*banexg.Ticker
	items, err = e.fetchTickers("FetchTicker", market.Type, args)
	if len(items) > 0 {
		return items[0], nil
	}
	return nil, err
}

func (e *Bybit) loadTickersArgs(symbols []string, params map[string]interface{}) (string, map[string]interface{}, map[string]struct{}, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return "", nil, nil, err
	}
	if err := setBybitSymbolArg(e, args, symbols); err != nil {
		return "", nil, nil, err
	}
	symbolSet := banexg.BuildSymbolSet(symbols)
	return marketType, args, symbolSet, nil
}

func (e *Bybit) fetchTickersWithArgs(opName string, symbols []string, params map[string]interface{}) ([]*banexg.Ticker, map[string]struct{}, *errs.Error) {
	marketType, args, symbolSet, err := e.loadTickersArgs(symbols, params)
	if err != nil {
		return nil, nil, err
	}
	if marketType == banexg.MarketOption && len(symbols) != 1 {
		if _, ok := args["symbol"]; !ok {
			if _, ok := args["baseCoin"]; !ok {
				tickers, err := e.fetchOptionTickersBySymbols(opName, symbols, args)
				if err != nil {
					return nil, nil, err
				}
				return tickers, symbolSet, nil
			}
		}
	}
	tickers, err := e.fetchTickers(opName, marketType, args)
	if err != nil {
		return nil, nil, err
	}
	// bulk lists also carry instruments that are not loaded markets (delisted, pre-listing): those have no symbol
	tickers = banexg.FilterByMarketType(e.Exchange, tickers, marketType, func(t *banexg.Ticker) string { return t.Symbol })
	return tickers, symbolSet, nil
}

func (e *Bybit) fetchOptionTickersBySymbols(opName string, symbols []string, args map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	baseGroups := make(map[string][]string)
	if len(symbols) == 0 { // the venue lists options per base coin: cover every base with a loaded option market
		e.MarketsLock.Lock()
		for _, m := range e.Markets {
			if m.Option && m.Active && m.Base != "" {
				baseGroups[m.Base] = nil
			}
		}
		e.MarketsLock.Unlock()
	}
	for _, sym := range symbols {
		market, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		base := market.Base
		if base == "" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "option symbol missing base coin: %v", sym)
		}
		baseGroups[base] = append(baseGroups[base], sym)
	}
	result := make([]*banexg.Ticker, 0, len(symbols))
	for base, group := range baseGroups {
		groupArgs := utils.SafeParams(args)
		groupArgs["baseCoin"] = base
		tickers, err := e.fetchTickers(opName, banexg.MarketOption, groupArgs)
		if err != nil {
			return nil, err
		}
		if group != nil {
			tickers = banexg.FilterTickers(tickers, banexg.BuildSymbolSet(group))
		}
		result = append(result, tickers...)
	}
	return result, nil
}

func (e *Bybit) fetchTickers(opName, marketType string, args map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if marketType == banexg.MarketOption {
		if _, ok := args["symbol"]; !ok {
			if _, ok := args["baseCoin"]; !ok {
				return nil, errs.NewMsg(errs.CodeParamRequired, "option tickers require symbol or baseCoin")
			}
		}
	}
	switch marketType {
	case banexg.MarketOption:
		args["category"] = "option"
	case banexg.MarketLinear:
		args["category"] = "linear"
	case banexg.MarketInverse:
		args["category"] = "inverse"
	default:
		args["category"] = "spot"
	}
	method := MethodPublicGetV5MarketTickers
	tryNum := e.GetRetryNum(opName, 1)
	if marketType == banexg.MarketOption {
		return parseTickers[*OptionTicker](e, marketType, method, args, tryNum)
	} else if marketType == banexg.MarketLinear || marketType == banexg.MarketInverse {
		return parseTickers[*FutureTicker](e, marketType, method, args, tryNum)
	} else {
		return parseTickers[*SpotTicker](e, marketType, method, args, tryNum)
	}
}

func parseTickers[T ITicker](e *Bybit, marketType, method string, args map[string]interface{}, tryNum int) ([]*banexg.Ticker, *errs.Error) {
	rsp := requestRetry[V5ListResult](e, method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	items := rsp.Result.List
	arr, err := decodeBybitList[T](items)
	if err != nil {
		return nil, err
	}
	var result = make([]*banexg.Ticker, 0, len(items))
	// the response's own time, so that a cached or delayed answer keeps the age the venue gave it
	var envelope struct {
		Time int64 `json:"time"`
	}
	timeStamp := e.MilliSeconds()
	if utils.UnmarshalString(rsp.Content, &envelope, utils.JsonNumDefault) == nil && envelope.Time > 0 {
		timeStamp = envelope.Time
	}
	for i, item := range arr {
		ticker := item.ToStdTicker(e, marketType, items[i])
		if ticker.Symbol == "" {
			continue
		}
		ticker.TimeStamp = timeStamp
		result = append(result, ticker)
	}
	return result, nil
}

func (t *BaseTicker) ToStdTicker(e *Bybit, marketType string, info map[string]interface{}) *banexg.Ticker {
	symbol := e.SymbolByID(t.Symbol, marketType)
	bid1 := parseBybitNum(t.Bid1Price)
	bid1Vol := parseBybitNum(t.Bid1Size)
	ask1 := parseBybitNum(t.Ask1Price)
	ask1Vol := parseBybitNum(t.Ask1Size)
	high := parseBybitNum(t.HighPrice24h)
	low := parseBybitNum(t.LowPrice24h)
	vol, quoteVol := bybitVolumes(marketType == banexg.MarketInverse, parseBybitNum(t.Volume24h), parseBybitNum(t.Turnover24h))
	if marketType == banexg.MarketOption {
		quoteVol = 0 // option turnover24h is the underlying notional at the index price, no premium turnover is served
	}
	lastPrice := parseBybitNum(t.LastPrice)
	return &banexg.Ticker{
		Symbol:      symbol,
		Bid:         bid1,
		BidVolume:   bid1Vol,
		Ask:         ask1,
		AskVolume:   ask1Vol,
		High:        high,
		Low:         low,
		Close:       lastPrice,
		Last:        lastPrice,
		BaseVolume:  vol,
		QuoteVolume: quoteVol,
		Info:        banexg.InfoOf(info),
	}
}

// applyBybitTickerOpen sets the 24h-ago price (prevPrice24h) as open and previous close; the percentage is derived from
// it rather than from the 4-digit rounded price24hPcnt.
func applyBybitTickerOpen(ticker *banexg.Ticker, open float64, info map[string]interface{}) {
	if ticker == nil {
		return
	}
	ticker.Open = open
	if open > 0 {
		ticker.PreviousClose = open
	}
	last := ticker.Last
	if last == 0 {
		last = ticker.Close
	}
	if last != 0 && open > 0 {
		ticker.Change = last - open
	}
	if open > 0 {
		ticker.Percentage = ticker.Change / open * 100
	}
	ticker.Info = banexg.InfoOf(info)
}

func (t *SpotTicker) ToStdTicker(e *Bybit, marketType string, info map[string]interface{}) *banexg.Ticker {
	res := t.BaseTicker.ToStdTicker(e, marketType, info)
	open := parseBybitNum(t.PrevPrice24h)
	// indexPrice, _ := strconv.ParseFloat(t.UsdIndexPrice, 64)
	applyBybitTickerOpen(res, open, info)
	return res
}

func (t *ContractTicker) ToStdTicker(e *Bybit, marketType string, info map[string]interface{}) *banexg.Ticker {
	res := t.BaseTicker.ToStdTicker(e, marketType, info)
	indexPrice := parseBybitNum(t.IndexPrice)
	//delvPrice, _ := strconv.ParseFloat(t.PredictedDeliveryPrice, 64)
	markPrice := parseBybitNum(t.MarkPrice)
	res.IndexPrice = indexPrice
	res.MarkPrice = markPrice
	res.OpenInterest = parseBybitNum(t.OpenInterest)
	return res
}

func (t *FutureTicker) ToStdTicker(e *Bybit, marketType string, info map[string]interface{}) *banexg.Ticker {
	res := t.ContractTicker.ToStdTicker(e, marketType, info)
	open := parseBybitNum(t.PrevPrice24h)
	// PrevPrice1h, OpenInterestValue, FundingRate, NextFundingTime, BasisRate, DeliveryFeeRate
	// DeliveryTime, Basis
	applyBybitTickerOpen(res, open, info)
	return res
}

func (t *OptionTicker) ToStdTicker(e *Bybit, marketType string, info map[string]interface{}) *banexg.Ticker {
	res := t.ContractTicker.ToStdTicker(e, marketType, info)
	// Bid1Iv, Ask1Iv, MarkIv, UnderlyingPrice, TotalVolume, TotalTurnover, Delta
	// Gamma, Vega, Theta
	// change24h is the 24h change ratio (live: lastPrice 3620, change24h 0.16586 -> price 24h ago 3105), no price is served
	if chg := parseBybitNum(t.Change24h); res.Last > 0 && chg > -1 {
		applyBybitTickerOpen(res, res.Last/(1+chg), info)
	}
	res.Info = banexg.InfoOf(info)
	return res
}

// FetchGreeks returns greeks and IV of option tickers (/v5/market/tickers?category=option). Bybit serves them only
// per symbol or per baseCoin: pass symbols, or params["baseCoin"] (e.g. "BTC") to get every option of that coin.
// Bybit reports no rho; IVs are decimals as served.
func (e *Bybit) FetchGreeks(symbols []string, params map[string]interface{}) ([]*banexg.OptionGreeks, *errs.Error) {
	args := utils.SafeParams(params)
	args[banexg.ParamMarket] = banexg.MarketOption
	if len(symbols) == 0 && args["baseCoin"] == nil && args["symbol"] == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "option greeks require symbols or baseCoin")
	}
	tickers, err := e.FetchTickers(symbols, args)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.OptionGreeks, 0, len(tickers))
	for _, t := range tickers {
		info := t.Info.Map()
		underlying := parseBybitNum(info["underlyingPrice"])
		if underlying == 0 {
			underlying = parseBybitNum(info["indexPrice"])
		}
		res = append(res, &banexg.OptionGreeks{
			Symbol: t.Symbol, TimeStamp: t.TimeStamp, Info: t.Info, Underlying: underlying,
			Delta: parseBybitNum(info["delta"]), Gamma: parseBybitNum(info["gamma"]),
			Vega: parseBybitNum(info["vega"]), Theta: parseBybitNum(info["theta"]),
			MarkIV: parseBybitNum(info["markIv"]), BidIV: parseBybitNum(info["bid1Iv"]),
			AskIV: parseBybitNum(info["ask1Iv"]), MarkPrice: parseBybitNum(info["markPrice"]),
		})
	}
	return res, nil
}
