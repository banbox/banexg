package binance

import (
	"context"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

/*
FetchTickers
fetches price tickers for multiple markets, statistical information calculated over the past 24 hours for each market

	:see: https://binance-docs.github.io/apidocs/spot/en/#24hr-ticker-price-change-statistics         # spot
	:see: https://binance-docs.github.io/apidocs/futures/en/#24hr-ticker-price-change-statistics      # swap
	:see: https://binance-docs.github.io/apidocs/delivery/en/#24hr-ticker-price-change-statistics     # future
	:see: https://binance-docs.github.io/apidocs/voptions/en/#24hr-ticker-price-change-statistics     # option
	:param str[]|None symbols: unified symbols of the markets to fetch the ticker for, all market tickers are returned if not assigned
	:param dict [params]: extra parameters specific to the exchange API endpoint
	:returns dict: a dictionary of `ticker structures <https://docs.ccxt.com/#/?id=ticker-structure>`
*/
func (e *Binance) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	method, err := tickersMethod(marketType, utils.PopMapVal(args, ParamMethod, ""), utils.PopMapVal(args, banexg.ParamQuoteOnly, false))
	if err != nil {
		return nil, err
	}
	tryNum := e.GetRetryNum("FetchTickers", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	tickers, err := e.parseTickersOf(rsp, method, marketType)
	if err != nil || len(symbols) == 0 {
		return tickers, err
	}
	return banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols)), nil
}

func (e *Binance) parseTickersOf(rsp *banexg.HttpRes, method, marketType string) ([]*banexg.Ticker, *errs.Error) {
	if method == MethodPublicGetTickerBookTicker || method == MethodFapiPublicGetTickerBookTicker || method == MethodDapiPublicGetTickerBookTicker {
		switch marketType {
		case banexg.MarketLinear:
			return parseTickers[*LinearBookTicker](rsp, e, marketType)
		case banexg.MarketInverse:
			return parseTickers[*InverseBookTicker](rsp, e, marketType)
		default:
			return parseTickers[*SpotBookTicker](rsp, e, marketType)
		}
	} else {
		switch marketType {
		case banexg.MarketOption:
			return parseTickers[*OptionTicker](rsp, e, marketType)
		case banexg.MarketLinear:
			return parseTickers[*LinearTicker](rsp, e, marketType)
		case banexg.MarketInverse:
			return parseTickers[*InverseTicker24hr](rsp, e, marketType)
		default:
			return parseTickers[*SpotTicker24hr](rsp, e, marketType)
		}
	}
}

func (e *Binance) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	var method string
	if market.Option {
		method = MethodEapiPublicGetTicker
	} else if market.Linear {
		method = MethodFapiPublicGetTicker24hr
	} else if market.Inverse {
		method = MethodDapiPublicGetTicker24hr
	} else {
		rolling := utils.PopMapVal(args, ParamRolling, false)
		if rolling {
			method = MethodPublicGetTicker
		} else {
			method = MethodPublicGetTicker24hr
		}
	}
	tryNum := e.GetRetryNum("FetchTicker", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	if method == MethodEapiPublicGetTicker {
		tickers, err := parseTickers[*OptionTicker](rsp, e, market.Type)
		if len(tickers) > 0 {
			return tickers[0], err
		}
		return nil, err
	} else if method == MethodFapiPublicGetTicker24hr {
		return parseTicker[*LinearTicker](rsp, e, market.Type)
	} else if method == MethodDapiPublicGetTicker24hr {
		tickers, err := parseTickers[*InverseTicker24hr](rsp, e, market.Type)
		if len(tickers) > 0 {
			return tickers[0], err
		}
		return nil, err
	} else if method == MethodPublicGetTicker {
		return parseTicker[*SpotTicker](rsp, e, market.Type)
	} else if method == MethodPublicGetTicker24hr {
		return parseTicker[*SpotTicker24hr](rsp, e, market.Type)
	} else {
		return nil, errs.NewMsg(errs.CodeNotSupport, "unsupport method: %v", method)
	}
}

func parseTickers[T IBnbTicker](rsp *banexg.HttpRes, e *Binance, marketType string) ([]*banexg.Ticker, *errs.Error) {
	var data = make([]T, 0)
	rspText := banexg.EnsureArrStr(rsp.Content)
	items, err := utils.UnmarshalStringMapArr(rspText, &data)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	var result = make([]*banexg.Ticker, 0, len(data))
	for i, item := range data {
		ticker := item.ToStdTicker(e, marketType, items[i])
		if ticker.Symbol == "" {
			continue
		}
		result = append(result, ticker)
	}
	return result, nil
}

func parseTicker[T IBnbTicker](rsp *banexg.HttpRes, e *Binance, marketType string) (*banexg.Ticker, *errs.Error) {
	var data = new(T)
	info, err := utils.UnmarshalStringMap(rsp.Content, &data)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	result := (*data).ToStdTicker(e, marketType, info)
	return result, nil
}

func (t *SpotTicker) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	highPrice, _ := strconv.ParseFloat(t.HighPrice, 64)
	lowPrice, _ := strconv.ParseFloat(t.LowPrice, 64)
	openPrice, _ := strconv.ParseFloat(t.OpenPrice, 64)
	lastPrice, _ := strconv.ParseFloat(t.LastPrice, 64)
	change, _ := strconv.ParseFloat(t.PriceChange, 64)
	percent, _ := strconv.ParseFloat(t.PriceChangePercent, 64)
	wAvgPrice, _ := strconv.ParseFloat(t.WeightedAvgPrice, 64)
	volume, _ := strconv.ParseFloat(t.Volume, 64)
	quoteVolume, _ := strconv.ParseFloat(t.QuoteVolume, 64)
	symbol := e.MarketByID(t.Symbol, marketType).SymbolOrEmpty()
	ticker := &banexg.Ticker{
		Symbol:      symbol,
		TimeStamp:   t.CloseTime,
		High:        highPrice,
		Low:         lowPrice,
		Open:        openPrice,
		Close:       lastPrice,
		Last:        lastPrice,
		Change:      change,
		Percentage:  percent,
		Vwap:        wAvgPrice,
		BaseVolume:  volume,
		QuoteVolume: quoteVolume,
		// rolling 24h ticker: priceChange = lastPrice - openPrice, so the open is the base (prevClosePrice stays in Info)
		PreviousClose: openPrice,
	}
	return ticker
}

func (t *BookTicker) SetStdTicker(ticker *banexg.Ticker) {
	bidPrice, _ := strconv.ParseFloat(t.BidPrice, 64)
	bidQty, _ := strconv.ParseFloat(t.BidQty, 64)
	askPrice, _ := strconv.ParseFloat(t.AskPrice, 64)
	askQty, _ := strconv.ParseFloat(t.AskQty, 64)
	ticker.Bid = bidPrice
	ticker.BidVolume = bidQty
	ticker.Ask = askPrice
	ticker.AskVolume = askQty
}

func (t *SpotBookTicker) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	symbol := e.MarketByID(t.Symbol, marketType).SymbolOrEmpty()
	ticker := &banexg.Ticker{
		Symbol: symbol,
	}
	t.BookTicker.SetStdTicker(ticker)
	ticker.Info = info
	ticker.TimeStamp = e.MilliSeconds()
	return ticker
}

func (t *LinearBookTicker) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	ticker := t.SpotBookTicker.ToStdTicker(e, marketType, info)
	ticker.TimeStamp = t.Time
	ticker.Info = info
	return ticker
}

func (t *InverseBookTicker) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	ticker := t.LinearBookTicker.ToStdTicker(e, marketType, info)
	ticker.Info = info
	return ticker
}

func (t *LinearTicker) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	ticker := t.SpotTicker.ToStdTicker(e, marketType, info)
	ticker.Info = info
	return ticker
}

func (t *SpotTicker24hr) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	ticker := t.LinearTicker.ToStdTicker(e, marketType, info)
	ticker.Symbol = e.MarketByID(t.Symbol, marketType).SymbolOrEmpty()
	ticker.Info = info
	t.BookTicker.SetStdTicker(ticker)
	return ticker
}

func (t *InverseTicker24hr) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	ticker := t.SpotTicker.ToStdTicker(e, marketType, info)
	ticker.Info = info
	baseVolume, _ := strconv.ParseFloat(t.BaseVolume, 64)
	ticker.BaseVolume = baseVolume
	// dapi volume counts contracts and there is no quoteVolume
	contracts, _ := strconv.ParseFloat(t.Volume, 64)
	ticker.QuoteVolume = banexg.FillCost(e.MarketByID(t.Symbol, marketType), contracts, 0)
	return ticker
}

func (t *OptionTicker) ToStdTicker(e *Binance, marketType string, info *banexg.Info) *banexg.Ticker {
	market := e.MarketByID(t.Symbol, marketType)
	unit := optUnit(market)
	ticker := &banexg.Ticker{
		Symbol:        market.SymbolOrEmpty(),
		TimeStamp:     t.CloseTime,
		Change:        optDiv(t.PriceChange, unit),
		Percentage:    t.PriceChangePercent * 100, // option priceChangePercent is a fraction (0.333 = 33.3%)
		PreviousClose: optDiv(t.Open, unit),
		Last:          optDiv(t.LastPrice, unit),
		Close:         optDiv(t.LastPrice, unit),
		Open:          optDiv(t.Open, unit),
		High:          optDiv(t.High, unit),
		Low:           optDiv(t.Low, unit),
		BaseVolume:    optQty(t.Volume, unit),
		QuoteVolume:   t.Amount,
		Bid:           optDiv(t.BidPrice, unit),
		Ask:           optDiv(t.AskPrice, unit),
	}
	return ticker
}

// tickersMethod picks the endpoint of FetchTickers: the 24h ticker, or the lighter book ticker (best bid/ask only)
// for ParamMethod "bookTicker" and for ParamQuoteOnly. Options have no book ticker: asking for it by name is an
// error, the neutral ParamQuoteOnly keeps the full ticker there.
func tickersMethod(marketType, inMethod string, quoteOnly bool) (string, *errs.Error) {
	if inMethod == "" && quoteOnly && marketType != banexg.MarketOption {
		inMethod = "bookTicker"
	}
	switch inMethod {
	case "":
		switch marketType {
		case banexg.MarketOption:
			return MethodEapiPublicGetTicker, nil
		case banexg.MarketLinear:
			return MethodFapiPublicGetTicker24hr, nil
		case banexg.MarketInverse:
			return MethodDapiPublicGetTicker24hr, nil
		}
		return MethodPublicGetTicker24hr, nil
	case "bookTicker":
		switch marketType {
		case banexg.MarketOption:
			return "", errs.NewMsg(errs.CodeParamInvalid, "option market dont support bookTicker")
		case banexg.MarketLinear:
			return MethodFapiPublicGetTickerBookTicker, nil
		case banexg.MarketInverse:
			return MethodDapiPublicGetTickerBookTicker, nil
		}
		return MethodPublicGetTickerBookTicker, nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "unsupported method: %v", inMethod)
}
