package cryptocom

import (
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// parseTicker converts a public/get-tickers row or a ticker.* push. The 24h change `c` is a ratio, not a percent.
// vv is the traded value in USD, so it is only the quote volume of USD quoted markets.
func (e *Cryptocom) parseTicker(t *TickerRsp, info *banexg.Info) *banexg.Ticker {
	last, ratio := float64(t.Last), float64(t.Change)
	open := last
	if ratio > -1 {
		open = last / (1 + ratio)
	}
	tk := &banexg.Ticker{
		Symbol:        e.SymbolByID(t.Instrument, ""),
		TimeStamp:     int64(t.Time),
		Bid:           float64(t.Bid),
		BidVolume:     float64(t.BidSize),
		Ask:           float64(t.Ask),
		AskVolume:     float64(t.AskSize),
		High:          float64(t.High),
		Low:           float64(t.Low),
		Open:          open,
		PreviousClose: open, // 24h rolling: c is the 24h change ratio
		Close:         last,
		Last:          last,
		Change:        last - open,
		Percentage:    utils.RoundTo(ratio*100, 10),
		BaseVolume:    float64(t.Volume),
		OpenInterest:  float64(t.OpenInt),
		Info:          info,
	}
	if m := e.MarketByID(t.Instrument, ""); m != nil && m.Quote == "USD" {
		tk.QuoteVolume = float64(t.VolumeUsd)
	}
	return tk
}

func (e *Cryptocom) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["instrument_name"] = market.ID
	items, infos, err := requestList[TickerRsp](e, "FetchTicker", MethodGetTickers, args)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	return e.parseTicker(items[0], infos[0]), nil
}

// FetchTickers returns the tickers of the symbols, or of every active market of the market type (params market).
// One request serves all instruments.
func (e *Cryptocom) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamMarket)
	delete(args, banexg.ParamContract)
	items, infos, err := requestList[TickerRsp](e, "FetchTickers", MethodGetTickers, args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	res := make([]*banexg.Ticker, 0, len(items))
	for i, it := range items {
		m := e.MarketByID(it.Instrument, "")
		if m == nil || set == nil && m.Type != marketType {
			continue
		}
		res = append(res, e.parseTicker(it, infos[i]))
	}
	return banexg.FilterTickers(res, set), nil
}

func newKline(c *CandleRsp) *banexg.Kline {
	return &banexg.Kline{Time: int64(c.Time), Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low),
		Close: float64(c.Close), Volume: float64(c.Volume)}
}

// FetchOHLCV returns candles ascending. start_ts is inclusive and end_ts exclusive. With since the candles are
// read forward from it (until, default now, ends the range); without since the newest limit candles are read
// backwards from until. The newest candle may still be forming.
func (e *Cryptocom) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = banexg.PopPriceType(e.Name, args); err != nil {
		return nil, err
	}
	period, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	secs := utils.TFToSecs(timeframe)
	tfMs := int64(secs) * 1000
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	forward := since > 0
	if limit <= 0 {
		limit = 100
		if forward {
			limit = math.MaxInt32
		}
	}
	args["instrument_name"], args["timeframe"] = market.ID, period
	var res []*banexg.Kline
	now, emptyRun := e.MilliSeconds(), 0
	for len(res) < limit {
		req := utils.SafeParams(args)
		count := min(maxCandles, limit-len(res))
		req["count"] = count
		// the venue returns the last `count` candles of [start_ts, end_ts), so paging forward
		// must bound every request to a window of `count` candles
		var end int64
		if forward {
			end = since + int64(count)*tfMs
			if until > 0 && until < end {
				end = until
			}
			req["start_ts"], req["end_ts"] = since, end
		} else if until > 0 {
			req["end_ts"] = until
		}
		raw, err := e.RequestData("FetchOHLCV", MethodGetCandles, req)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Data []*CandleRsp `json:"data"`
		}
		if err = utils.UnmarshalTo(raw, &rsp); err != nil {
			return nil, err
		}
		page := make([]*banexg.Kline, 0, len(rsp.Data))
		for _, c := range rsp.Data {
			page = append(page, newKline(c))
		}
		slices.SortFunc(page, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
		if forward {
			res = append(res, page...)
			if len(page) == 0 {
				emptyRun++
			} else {
				emptyRun = 0
			}
			// a short or empty window is a gap, not the end of the data
			if end >= now || (until > 0 && end >= until) || emptyRun >= maxEmptyWindows {
				break
			}
			since = end
			continue
		}
		if len(page) == 0 {
			break
		}
		res = append(page, res...)
		until = page[0].Time
		if len(page) < count {
			break
		}
	}
	if len(res) > limit {
		if forward {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

func newBook(market *banexg.Market, ts, seq int64, asks, bids [][2]float64, limit, depth int) *banexg.OrderBook {
	return banexg.NewOrderBook(market.Symbol, ts, seq, asks, bids, depth, limit)
}

// bookLevels converts [price, size, orders] rows to [price, size] deltas.
func bookLevels(rows [][]utils.Num) [][2]float64 {
	res := make([][2]float64, 0, len(rows))
	for _, r := range rows {
		if len(r) >= 2 {
			res = append(res, [2]float64{float64(r[0]), float64(r[1])})
		}
	}
	return res
}

func (e *Cryptocom) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	depth := maxBookDepth
	if limit > 0 {
		depth = min(limit, maxBookDepth)
	}
	args["instrument_name"], args["depth"] = market.ID, depth
	items, _, err := requestList[BookRsp](e, "FetchOrderBook", MethodGetBook, args)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty order book of %s", symbol)
	}
	b := items[0]
	return newBook(market, int64(b.Time), 0, bookLevels(b.Asks), bookLevels(b.Bids), limit, depth), nil
}

const hourMs = int64(3600 * 1000)

// latestValue reads the newest row of a public/get-valuations series (rows come newest first).
func (e *Cryptocom) latestValue(caller string, market *banexg.Market, kind string, args map[string]interface{}) (*ValueRsp, *banexg.Info, *errs.Error) {
	req := utils.SafeParams(args)
	req["instrument_name"], req["valuation_type"], req["count"] = market.ID, kind, 1
	items, infos, err := requestList[ValueRsp](e, caller, MethodGetValuations, req)
	if err != nil || len(items) == 0 {
		return nil, nil, err
	}
	return items[0], infos[0], nil
}

// FetchFundingRate returns the hourly rate settling at the end of the current hour (funding_rate) and the
// estimated rate of the next interval (estimated_funding_rate) as NextFundingRate.
func (e *Cryptocom) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	cur, info, err := e.latestValue("FetchFundingRate", market, "funding_rate", args)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	res := &banexg.FundingRateCur{
		Symbol: market.Symbol, FundingRate: float64(cur.Value), Timestamp: int64(cur.Time), Interval: "1h", Info: info,
		FundingTimestamp: (int64(cur.Time)/hourMs + 1) * hourMs,
	}
	if next, _, err := e.latestValue("FetchFundingRate", market, "estimated_funding_rate", args); err != nil {
		return nil, err
	} else if next != nil {
		res.NextFundingRate = float64(next.Value)
		res.NextFundingTimestamp = res.FundingTimestamp
	}
	return res, nil
}

// FetchFundingRates covers the given perpetuals, or every active perpetual of the market type. The venue has no
// bulk endpoint (two requests per instrument), so they run fundingWorkers at a time under the rate limiter. On a
// failure no further instrument is started and the rates read so far are returned with the error.
func (e *Cryptocom) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var (
		res    []*banexg.FundingRateCur
		failed *errs.Error
		lock   sync.Mutex
		wg     sync.WaitGroup
	)
	slots := make(chan struct{}, fundingWorkers)
	for _, m := range e.allMarkets() {
		_, wanted := set[m.Symbol]
		if !m.Swap || !m.Active || !(set == nil && m.Type == marketType || wanted) {
			continue
		}
		slots <- struct{}{}
		lock.Lock()
		stop := failed != nil
		lock.Unlock()
		if stop {
			break
		}
		wg.Add(1)
		go func(symbol string) {
			defer func() { <-slots; wg.Done() }()
			cur, err := e.FetchFundingRate(symbol, utils.SafeParams(args))
			lock.Lock()
			defer lock.Unlock()
			if err == nil {
				res = append(res, cur)
			} else if err.Code != errs.CodeDataNotFound && failed == nil {
				failed = err
			}
		}(m.Symbol)
	}
	wg.Wait()
	sort.Slice(res, func(i, j int) bool { return res[i].Symbol < res[j].Symbol })
	return res, failed
}

const fundingWorkers = 24

// FetchFundingRateHistory returns the hourly settled rates ascending (funding_hist, newest first on the wire).
// With since the oldest limit rows from since are returned, otherwise the newest limit rows.
func (e *Cryptocom) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for cryptocom FetchFundingRateHistory")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["instrument_name"], args["valuation_type"], args["count"] = market.ID, "funding_hist", 1000
	if since > 0 {
		args["start_ts"] = since
	}
	return banexg.FundingBackward(since, until, limit, 100, func(before int64) ([]*banexg.FundingRate, *errs.Error) {
		req := utils.SafeParams(args)
		if before > 0 {
			req["end_ts"] = before
		}
		items, infos, err := requestList[ValueRsp](e, "FetchFundingRateHistory", MethodGetValuations, req)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(items))
		for i, it := range items {
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.Value), Timestamp: int64(it.Time), Info: infos[i]})
		}
		return res, nil
	})
}
