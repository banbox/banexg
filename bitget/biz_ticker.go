package bitget

import (
	"sort"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// argProductTypes resolves the productTypes to query: raw param productType wins, then settleCoins (linear).
func (e *Bitget) argProductTypes(args map[string]interface{}, marketType string) []string {
	if pt := utils.PopMapVal(args, "productType", ""); pt != "" {
		return []string{pt}
	}
	return e.productTypes(marketType, utils.PopMapVal(args, banexg.ParamSettleCoins, []string(nil)))
}

func (e *Bitget) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	method := MethodSpotGetTickers
	if market.Contract {
		method = MethodMixGetTicker
		args["productType"] = productTypeOf(market)
	}
	data, err := request[any](e, method, args)
	if err != nil {
		return nil, err
	}
	arr, raws, err := decodeItems[Ticker](data)
	if err != nil {
		return nil, err
	}
	if len(arr) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
	}
	return e.parseTicker(&arr[0], raws[0], market.Type), nil
}

func (e *Bitget) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	var result []*banexg.Ticker
	if marketType == banexg.MarketSpot || marketType == banexg.MarketMargin {
		marketType = banexg.MarketSpot
		data, err := request[any](e, MethodSpotGetTickers, args)
		if err != nil {
			return nil, err
		}
		if result, err = e.parseTickers(data, marketType); err != nil {
			return nil, err
		}
	} else {
		for _, pt := range e.argProductTypes(args, marketType) {
			query := utils.SafeParams(args)
			query["productType"] = pt
			data, err := request[any](e, MethodMixGetTickers, query)
			if err != nil {
				return nil, err
			}
			items, err := e.parseTickers(data, marketTypeOfProduct(pt))
			if err != nil {
				return nil, err
			}
			result = append(result, items...)
		}
	}
	return banexg.FilterTickers(result, banexg.BuildSymbolSet(symbols)), nil
}

func (e *Bitget) parseTickers(data any, marketType string) ([]*banexg.Ticker, *errs.Error) {
	arr, raws, err := decodeItems[Ticker](data)
	if err != nil {
		return nil, err
	}
	result := make([]*banexg.Ticker, len(arr))
	for i := range arr {
		result[i] = e.parseTicker(&arr[i], raws[i], marketType)
	}
	return result, nil
}

func (e *Bitget) FetchTickerPrice(symbol string, params map[string]interface{}) (map[string]float64, *errs.Error) {
	tickers, err := e.fetchTickersOf(symbol, params)
	if err != nil {
		return nil, err
	}
	return banexg.TickersToPriceMap(tickers, nil), nil
}

func (e *Bitget) FetchLastPrices(symbols []string, params map[string]interface{}) ([]*banexg.LastPrice, *errs.Error) {
	tickers, err := e.FetchTickers(symbols, params)
	if err != nil {
		return nil, err
	}
	return banexg.TickersToLastPrices(tickers, nil), nil
}

func (e *Bitget) fetchTickersOf(symbol string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if symbol == "" {
		return e.FetchTickers(nil, params)
	}
	return e.FetchTickers([]string{symbol}, params)
}

func (e *Bitget) parseTicker(t *Ticker, info map[string]interface{}, marketType string) *banexg.Ticker {
	open := parseFloat(t.Open24h)
	if open == 0 {
		open = parseFloat(t.Open)
	}
	last := parseFloat(t.LastPr)
	change, pct := last-open, 0.0
	if open > 0 {
		pct = change / open * 100
	}
	return &banexg.Ticker{
		Symbol: e.symbolOf(t.Symbol, marketType), TimeStamp: parseInt(t.Ts),
		Bid: parseFloat(t.BidPr), BidVolume: parseFloat(t.BidSz),
		Ask: parseFloat(t.AskPr), AskVolume: parseFloat(t.AskSz),
		High: parseFloat(t.High24h), Low: parseFloat(t.Low24h), Open: open, Close: last, Last: last,
		Change: change, Percentage: pct,
		BaseVolume: parseFloat(t.BaseVolume), QuoteVolume: parseFloat(t.QuoteVolume),
		MarkPrice: parseFloat(t.MarkPrice), IndexPrice: parseFloat(t.IndexPrice), Info: info,
	}
}

func (e *Bitget) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	method := MethodSpotGetOrderbook
	if market.Contract {
		method = MethodMixGetMergeDepth
		args["productType"] = productTypeOf(market)
		args["limit"] = mixDepthLimit(limit)
	} else if limit > 0 {
		args["limit"] = strconv.Itoa(min(limit, 150))
	}
	book, err := request[OrderBook](e, method, args)
	if err != nil {
		return nil, err
	}
	return parseOrderBook(market.Symbol, &book, limit), nil
}

// mixDepthLimit maps a wanted depth onto the values merge-depth accepts: 1, 5, 15, 50 or max.
func mixDepthLimit(limit int) string {
	for _, n := range []int{1, 5, 15, 50} {
		if limit > 0 && limit <= n {
			return strconv.Itoa(n)
		}
	}
	return "max"
}

func parseBookSide(levels [][]numStr, limit int) [][2]float64 {
	if limit > 0 && len(levels) > limit {
		levels = levels[:limit]
	}
	res := make([][2]float64, 0, len(levels))
	for _, lvl := range levels {
		if len(lvl) >= 2 {
			res = append(res, [2]float64{parseFloat(string(lvl[0])), parseFloat(string(lvl[1]))})
		}
	}
	return res
}

func parseOrderBook(symbol string, ob *OrderBook, limit int) *banexg.OrderBook {
	asks, bids := parseBookSide(ob.Asks, limit), parseBookSide(ob.Bids, limit)
	return &banexg.OrderBook{
		Symbol: symbol, TimeStamp: parseInt(ob.Ts),
		Asks: banexg.NewOdBookSide(false, len(asks), asks), Bids: banexg.NewOdBookSide(true, len(bids), bids),
		Limit: limit, Cache: make([]map[string]string, 0),
	}
}

// granularity returns the candle granularity name of a banexg timeframe for the market.
func granularity(market *banexg.Market, timeframe string) (string, *errs.Error) {
	table := timeFrameMap
	if market.Spot {
		table = spotTimeFrameMap
	}
	if gran, ok := table[timeframe]; ok {
		return gran, nil
	}
	return "", errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe for bitget %s: %s", market.Type, timeframe)
}

func (e *Bitget) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	gran, err := granularity(market, timeframe)
	if err != nil {
		return nil, err
	}
	tfMS := int64(utils.TFToSecs(timeframe)) * 1000
	recent, history := MethodMixGetCandles, MethodMixGetHistoryCandles
	if market.Spot {
		recent, history = MethodSpotGetCandles, MethodSpotGetHistoryCandles
	}
	switch price := utils.PopMapVal(args, "price", ""); price {
	case "":
	case "mark", "index":
		if !market.Contract {
			return nil, errs.NewMsg(errs.CodeNotSupport, "spot market does not support %s klines", price)
		}
		recent, history = "", MethodMixGetHistoryMarkCandle
		if price == "index" {
			history = MethodMixGetHistoryIdxCandle
		}
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "bitget does not support %s klines", price)
	}
	args["symbol"] = market.ID
	args["granularity"] = gran
	if market.Contract {
		args["productType"] = productTypeOf(market)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if limit <= 0 {
		limit = 100
	}
	return e.fetchKlines(recent, history, args, tfMS, since, until, limit)
}

// fetchKlines pages candles. Bitget returns the LAST `limit` candles of the requested range, so forward
// paging bounds every request with endTime = start + n*tf. The recent endpoint only serves a window of
// latest candles, older data (and mark/index klines, recent == "") comes from the history endpoint.
func (e *Bitget) fetchKlines(recent, history string, args map[string]interface{}, tfMS, since, until int64, limit int) ([]*banexg.Kline, *errs.Error) {
	now := time.Now().UnixMilli()
	pick := func(ts int64) (string, int) {
		if recent != "" && now-ts < 900*tfMS {
			return recent, 1000
		}
		return history, 200
	}
	// query returns the candles opening in [start, end). The recent endpoints take an exclusive startTime and an
	// inclusive endTime, the history ones only an endTime that excludes the candle opening at it.
	query := func(start, end int64, n int, method string) ([]*banexg.Kline, *errs.Error) {
		q := utils.SafeParams(args)
		q["limit"] = strconv.Itoa(n)
		isRecent := method == recent
		if start > 0 && isRecent {
			q["startTime"] = strconv.FormatInt(start-1, 10)
		}
		if end > 0 {
			if isRecent {
				end--
			}
			q["endTime"] = strconv.FormatInt(end, 10)
		}
		rows, err := request[[][]string](e, method, q)
		return parseOHLCV(rows), err
	}
	if since <= 0 {
		method, maxN := pick(now)
		if until > 0 {
			method, maxN = pick(until)
		} else if recent == "" {
			until = now
		}
		return query(0, until, min(limit, maxN), method)
	}
	if until <= 0 {
		until = now
	}
	var out []*banexg.Kline
	for cur := since; cur < until && len(out) < limit; {
		method, maxN := pick(cur)
		n := min(limit-len(out), maxN)
		end := min(cur+int64(n)*tfMS, until)
		rows, err := query(cur, end, n, method)
		if err != nil {
			return nil, err
		}
		next := end
		for _, k := range rows {
			if k.Time >= cur && k.Time < until {
				out = append(out, k)
			}
		}
		if len(rows) > 0 && rows[len(rows)-1].Time+tfMS > cur {
			next = rows[len(rows)-1].Time + tfMS
		}
		cur = next
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// parseOHLCV parses [ts, open, high, low, close, baseVol, usdtVol(, quoteVol)] rows (already ascending).
func parseOHLCV(rows [][]string) []*banexg.Kline {
	res := make([]*banexg.Kline, 0, len(rows))
	for _, row := range rows {
		if len(row) < 6 {
			continue
		}
		quote := 0.0
		if len(row) > 7 {
			quote = parseFloat(row[7])
		} else if len(row) > 6 {
			quote = parseFloat(row[6])
		}
		res = append(res, &banexg.Kline{
			Time: parseInt(row[0]), Open: parseFloat(row[1]), High: parseFloat(row[2]),
			Low: parseFloat(row[3]), Close: parseFloat(row[4]), Volume: parseFloat(row[5]), Quote: quote,
		})
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res
}
