package bingx

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// decodeRows decodes a `data` that is an array, or a single object (the swap ticker returns an object when
// a symbol is given).
func decodeRows[T any](raw json.RawMessage) ([]*T, []*banexg.Info, *errs.Error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		return utils.DecodeList[T](raw)
	}
	item, info, err := utils.DecodeItem[T](raw)
	if err != nil {
		return nil, nil, err
	}
	return []*T{item}, []*banexg.Info{info}, nil
}

func (e *BingX) listTickers(marketType, id string, args map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	method := MethodLinGetTicker
	if marketType == banexg.MarketSpot {
		method = MethodSpotGetTicker
	}
	if id != "" {
		args["symbol"] = id
	}
	raw, err := e.RequestData("FetchTickers", method, args)
	if err != nil {
		return nil, err
	}
	items, infos, err := decodeRows[ticker](raw)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(items))
	for i, it := range items {
		res = append(res, parseTicker(e, it, marketType, infos[i]))
	}
	return res, nil
}

func parseTicker(e *BingX, t *ticker, marketType string, info *banexg.Info) *banexg.Ticker {
	last, open := float64(t.Last), float64(t.Open)
	res := &banexg.Ticker{
		Symbol: e.SymbolByID(t.Symbol, marketType), TimeStamp: t.CloseTime,
		Bid: float64(t.BidPrice), BidVolume: float64(t.BidQty), Ask: float64(t.AskPrice), AskVolume: float64(t.AskQty),
		High: float64(t.High), Low: float64(t.Low), Open: open, PreviousClose: open, Close: last, Last: last, // 24h rolling: open is the price 24h ago
		BaseVolume: float64(t.Volume), QuoteVolume: float64(t.QuoteVol), Info: info,
	}
	if res.TimeStamp == 0 {
		res.TimeStamp = e.MilliSeconds()
	}
	if open > 0 {
		res.Change = last - open
		res.Percentage = res.Change / open * 100
	}
	return res
}

func (e *BingX) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tickers, err := e.listTickers(market.Type, market.ID, args)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
	}
	return tickers[0], nil
}

func (e *BingX) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamContract)
	var res []*banexg.Ticker
	for _, mt := range types {
		tickers, err := e.listTickers(mt, "", utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		res = append(res, banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols))...)
	}
	return res, nil
}

// spotKlineZone pins spot candles to UTC: the endpoint anchors them to UTC+8 (daily and longer bars start at
// 16:00 UTC) unless timeZone is given.
func spotKlineZone(args map[string]interface{}) {
	if _, ok := args["timeZone"]; !ok {
		args["timeZone"] = 0
	}
}

// spotMinuteRetentionMS is how far back the spot kline endpoint serves 1m candles, kept a minute
// inside the venue's 7 days so that a clamped request is still accepted.
const spotMinuteRetentionMS = 7*24*60*60*1000 - 60*1000

// FetchOHLCV returns ascending klines. The endpoints answer newest-first; with since the earliest `limit` bars
// from since are returned, without since the latest `limit` bars (max 1440). params: until (end time ms).
func (e *BingX) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	interval, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	args["symbol"], args["interval"] = market.ID, interval
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	// spot 1m candles are kept for a few days only and an older range is rejected: like a listing
	// date, the retention bounds the history
	if market.Spot && timeframe == "1m" && since > 0 {
		if oldest := e.MilliSeconds() - spotMinuteRetentionMS; since < oldest {
			if until > 0 && until < oldest {
				return []*banexg.Kline{}, nil
			}
			since = oldest
		}
	}
	if since > 0 {
		args["startTime"] = since
	}
	if until > 0 {
		args["endTime"] = until
	}
	if limit > 0 {
		args["limit"] = min(limit, 1440)
	}
	var res []*banexg.Kline
	if market.Spot {
		spotKlineZone(args)
		rows, err := reqData[[][]utils.Num](e, "FetchOHLCV", MethodSpotGetKline, args)
		if err != nil && err.Code != errs.CodeDataNotFound {
			return nil, err
		}
		for _, r := range rows {
			if len(r) < 8 {
				continue
			}
			res = append(res, &banexg.Kline{Time: int64(r[0]), Open: float64(r[1]), High: float64(r[2]), Low: float64(r[3]),
				Close: float64(r[4]), Volume: float64(r[5]), Quote: float64(r[7])})
		}
	} else {
		rows, err := reqData[[]swapKline](e, "FetchOHLCV", MethodLinGetKline, args)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			res = append(res, &banexg.Kline{Time: r.Time, Open: float64(r.Open), High: float64(r.High), Low: float64(r.Low),
				Close: float64(r.Close), Volume: float64(r.Volume)})
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	return res, nil
}

// swapDepthLimits are the levels accepted by the swap depth endpoint.
var swapDepthLimits = []int{5, 10, 20, 50, 100, 500, 1000}

func (e *BingX) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	method, n := MethodSpotGetDepth, min(limit, 1000)
	if !market.Spot {
		method, n = MethodLinGetDepth, 1000
		for _, l := range swapDepthLimits {
			if max(limit, 20) <= l {
				n = l
				break
			}
		}
	}
	if n > 0 {
		args["limit"] = n
	}
	d, err := reqData[depth](e, "FetchOrderBook", method, args)
	if err != nil {
		return nil, err
	}
	return toBook(market.Symbol, &d, limit), nil
}

// toBook converts a depth payload to an OrderBook; the exchange lists asks worst-first, OdBookSide sorts.
func toBook(symbol string, d *depth, limit int) *banexg.OrderBook {
	side := func(isBuy bool, levels [][2]utils.Num) *banexg.OdBookSide {
		deltas := make([][2]float64, len(levels))
		for i, l := range levels {
			deltas[i] = [2]float64{float64(l[0]), float64(l[1])}
		}
		depthN := len(deltas)
		if limit > 0 {
			depthN = min(depthN, limit)
		}
		return banexg.NewOdBookSide(isBuy, depthN, deltas)
	}
	ts := max(d.Ts, d.T)
	return &banexg.OrderBook{
		Symbol:    symbol,
		TimeStamp: ts,
		Asks:      side(false, d.Asks),
		Bids:      side(true, d.Bids),
		Limit:     limit,
	}
}

// ---------------------------------- funding ----------------------------------

func (e *BingX) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	rates, err := e.FetchFundingRates([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(rates) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return rates[0], nil
}

// FetchFundingRates returns the current funding rate with mark/index price; no symbols means all linear swaps.
func (e *BingX) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	if len(symbols) == 1 {
		m, err := e.GetMarket(symbols[0])
		if err != nil {
			return nil, err
		}
		if !m.Linear {
			return nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding rate needs a linear swap: %s", symbols[0])
		}
		args["symbol"] = m.ID
	} else if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	items, infos, err := reqList[premium](e, "FetchFundingRates", MethodLinGetPremium, "", args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.FundingRateCur
	for i, it := range items {
		sym := e.SymbolByID(it.Symbol, banexg.MarketLinear)
		if _, ok := set[sym]; len(set) > 0 && !ok {
			continue
		}
		res = append(res, &banexg.FundingRateCur{
			Symbol: sym, FundingRate: float64(it.FundingRate), Timestamp: max(it.UpdateTime, e.MilliSeconds()),
			MarkPrice: float64(it.MarkPrice), IndexPrice: float64(it.IndexPrice),
			NextFundingTimestamp: it.NextTime, Info: infos[i],
		})
	}
	return res, nil
}

// FetchFundingRateHistory returns settled funding rates ascending (limit max 1000).
func (e *BingX) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Linear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding history needs a linear swap: %s", symbol)
	}
	args["symbol"] = market.ID
	if since > 0 {
		args["startTime"] = since
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["endTime"] = until
	}
	if limit > 0 {
		args["limit"] = min(limit, 1000)
	}
	items, infos, err := reqList[fundingItem](e, "FetchFundingRateHistory", MethodLinGetFundHist, "", args)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.FundingRate, 0, len(items))
	for i, it := range items {
		res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.Rate), Timestamp: it.Time, Info: infos[i]})
	}
	slices.SortFunc(res, func(a, b *banexg.FundingRate) int { return int(a.Timestamp - b.Timestamp) })
	return res, nil
}
