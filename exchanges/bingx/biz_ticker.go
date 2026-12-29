package bingx

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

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
	var served []string
	if !market.Spot {
		served = []string{banexg.PriceTypeMark}
	}
	price, err := banexg.PopPriceType(e.Name, args, served...)
	if err != nil {
		return nil, err
	}
	args["symbol"], args["interval"] = market.ID, interval
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	secs, err_ := utils.TFToSecSafe(timeframe)
	if err_ != nil {
		return nil, errs.New(errs.CodeInvalidTimeFrame, err_)
	}
	tfMS, now := int64(secs)*1000, e.MilliSeconds()
	n := limit
	if n <= 0 && since > 0 {
		n = 500
	}
	// spot 1m candles are kept for a few days only and an older range is rejected: like a listing
	// date, the retention bounds the history
	if market.Spot && timeframe == "1m" && since > 0 {
		if oldest := now - spotMinuteRetentionMS; since < oldest {
			if until > 0 && until < oldest {
				return []*banexg.Kline{}, nil
			}
			since = oldest
		}
	}
	// the spot endpoint refuses starts older than a few days, other timeframes read those from the history endpoint
	recent := now - spotRecentMS
	if timeframe == "1m" {
		recent = 0
	}
	if market.Spot && since <= 0 && until > 0 && until < recent {
		if n <= 0 {
			n = 500
		}
		since = max(1, until-int64(n-1)*tfMS)
	}
	if since <= 0 {
		if until > 0 {
			args["endTime"] = until
		}
		if n > 0 {
			args["limit"] = min(n, maxKlineRows)
		}
		res, err := e.klinePage(market, price, MethodSpotGetKline, args)
		if err == nil && price != "" {
			banexg.ClearVolume(res)
		}
		return res, err
	}
	// the history endpoint opens days (and everything above 4h) at UTC+8: build those from 4h candles
	if market.Spot && since < recent && tfMS > 4*hourMS {
		return e.mergedSpotOHLCV(market, tfMS, since, until, n, args)
	}
	// forward: the venue answers with the newest rows of a range, so every request ends `count` bars after its start
	end := now
	if until > 0 {
		end = min(until, now)
	}
	var res []*banexg.Kline
	for cur := since; cur <= end && len(res) < n; {
		method, maxRows := MethodSpotGetKline, maxKlineRows
		pageEnd := end
		if market.Spot && cur < recent {
			method, maxRows, pageEnd = MethodSpotGetHisKline, maxHisKlineRows, min(end, recent-1)
		}
		count := min(n-len(res), maxRows)
		pageEnd = min(pageEnd, cur+int64(count)*tfMS-1)
		req := utils.SafeParams(args)
		req["startTime"], req["endTime"], req["limit"] = cur, pageEnd, count
		rows, err := e.klinePage(market, price, method, req)
		if err != nil {
			return nil, err
		}
		for _, k := range rows {
			if k.Time >= cur && k.Time <= pageEnd {
				res = append(res, k)
			}
		}
		cur = pageEnd + 1
	}
	if price != "" {
		banexg.ClearVolume(res)
	}
	if len(res) > n {
		res = res[:n]
	}
	return res, nil
}

// klinePage requests and parses one kline page; spotMethod is used for spot markets only.
func (e *BingX) klinePage(market *banexg.Market, price, spotMethod string, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	var res []*banexg.Kline
	if market.Spot {
		spotKlineZone(args)
		rows, err := reqData[[][]utils.Num](e, "FetchOHLCV", spotMethod, args)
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
		method := MethodLinGetKline
		if price == banexg.PriceTypeMark {
			method = MethodLinGetMarkKline
		}
		rows, err := reqData[[]swapKline](e, "FetchOHLCV", method, args)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			res = append(res, &banexg.Kline{Time: cmp.Or(r.Time, r.OpenTime), Open: float64(r.Open), High: float64(r.High),
				Low: float64(r.Low), Close: float64(r.Close), Volume: float64(r.Volume)})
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
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["limit"] = 1000
	return banexg.FundingBackward(since, until, limit, 100, func(before int64) ([]*banexg.FundingRate, *errs.Error) {
		req := utils.SafeParams(args)
		if before > 0 {
			req["endTime"] = before
		}
		items, infos, err := reqList[fundingItem](e, "FetchFundingRateHistory", MethodLinGetFundHist, "", req)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(items))
		for i, it := range items {
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.Rate), Timestamp: it.Time, Info: infos[i]})
		}
		return res, nil
	})
}

// mergedSpotOHLCV builds spot bars longer than 4h from 4h candles; months follow the calendar.
func (e *BingX) mergedSpotOHLCV(market *banexg.Market, tfMS, since, until int64, limit int, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	const baseMS = 4 * hourMS
	months := int(tfMS / (30 * 24 * hourMS)) // 0 below a month
	open := func(ms int64) int64 { return utils.AlignTfMSecs(ms, tfMS) }
	next := func(bar int64) int64 { return bar + tfMS }
	if months > 0 {
		open = func(ms int64) int64 {
			y, m, _ := time.UnixMilli(ms).UTC().Date()
			return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
		}
		next = func(bar int64) int64 { return time.UnixMilli(bar).UTC().AddDate(0, months, 0).UnixMilli() }
	}
	start := open(since)
	if start < since {
		start = next(start)
	}
	// [start, end) holds the hours of up to limit bars, the last of them complete
	end := start
	for i := 0; i < limit && end <= e.MilliSeconds() && (until <= 0 || end <= until); i++ {
		end = next(end)
	}
	if end == start {
		return []*banexg.Kline{}, nil
	}
	req := utils.SafeParams(args)
	delete(req, "symbol")
	delete(req, "interval")
	req[banexg.ParamMarket] = market.Type
	req[banexg.ParamUntil] = end - 1
	rows, err := e.FetchOHLCV(market.Symbol, "4h", start, int((end-start)/baseMS)+1, req)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Kline
	for _, k := range rows {
		bar := *k
		bar.Time = open(k.Time)
		if n := len(res); n > 0 && res[n-1].Time == bar.Time {
			b := res[n-1]
			b.High, b.Low, b.Close = max(b.High, k.High), min(b.Low, k.Low), k.Close
			b.Volume += k.Volume
			b.Quote += k.Quote
			continue
		}
		res = append(res, &bar)
	}
	return res, nil
}
