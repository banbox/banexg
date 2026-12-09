package ig

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// symbolMarkets loads markets and resolves symbols (every loaded market when none is given).
func (e *IG) symbolMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	markets, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	if len(symbols) == 0 {
		res := make([]*banexg.Market, 0, len(markets))
		for _, m := range markets {
			res = append(res, m)
		}
		return res, nil
	}
	res := make([]*banexg.Market, 0, len(symbols))
	for _, s := range symbols {
		m, err := e.GetMarket(s)
		if err != nil {
			return nil, err
		}
		res = append(res, m)
	}
	return res, nil
}

// quote is a snapshot of one market with real (unscaled) prices.
type quote struct {
	m                              *banexg.Market
	bid, ask, high, low, chg, pctg float64
	info                           *banexg.Info
}

// fetchQuotes requests the snapshots of markets. Snapshot prices are divided by the scaling factor.
func (e *IG) fetchQuotes(markets []*banexg.Market, params map[string]interface{}) ([]*quote, *errs.Error) {
	epics := make([]string, len(markets))
	byEpic := make(map[string]*banexg.Market, len(markets))
	for i, m := range markets {
		epics[i], byEpic[m.ID] = m.ID, m
	}
	items, infos, err := e.fetchDetails(epics, "SNAPSHOT_ONLY", params)
	if err != nil {
		return nil, err
	}
	res := make([]*quote, 0, len(items))
	for i, d := range items {
		m := byEpic[d.Instrument.Epic]
		if m == nil && len(items) == len(markets) { // the epic is missing from snapshot-only rows
			m = markets[i]
		}
		if m == nil {
			continue
		}
		div := scaleOf(&d.Snapshot)
		if div == 1 {
			div = marketScale(m)
		}
		s, dec := &d.Snapshot, m.Precision.Price
		res = append(res, &quote{m: m, bid: unscale(float64(s.Bid), div, dec), ask: unscale(float64(s.Offer), div, dec),
			high: unscale(float64(s.High), div, dec), low: unscale(float64(s.Low), div, dec),
			chg: unscale(float64(s.NetChange), div, dec), pctg: float64(s.PercentageChange), info: infos[i]})
	}
	return res, nil
}

func (e *IG) parseTicker(q *quote) *banexg.Ticker {
	mid := (q.bid + q.ask) / 2
	t := &banexg.Ticker{
		Symbol: q.m.Symbol, TimeStamp: e.MilliSeconds(), Bid: q.bid, Ask: q.ask, High: q.high, Low: q.low,
		Last: mid, Close: mid, Average: mid, Change: q.chg, Percentage: q.pctg, Info: q.info,
	}
	// IG gives only the net change on the day (vs the previous close); derive the close so that
	// Change = Last - PreviousClose and Percentage = Change/PreviousClose*100 hold exactly.
	if prev := mid - q.chg; mid > 0 && prev > 0 {
		t.PreviousClose, t.Percentage = prev, q.chg/prev*100
	}
	return t
}

func (e *IG) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty market snapshot")
	}
	return tickers[0], nil
}

// FetchTickers returns the snapshots of the symbols, or of every loaded market when none is given.
// last/close are the mid price because CFDs have no exchange trades. A closed market has bid = ask = 0.
func (e *IG) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	quotes, err := e.fetchQuotes(markets, params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, len(quotes))
	for i, q := range quotes {
		res[i] = e.parseTicker(q)
	}
	return res, nil
}

const (
	priceTimeFmt  = "2006-01-02T15:04:05"
	pricePageSize = 50
	defCandles    = 500
)

// pick returns the price of a candle component; ok is false when the side is missing.
func pick(p PricePoint, comp string) (float64, bool) {
	switch comp {
	case "bid":
		if p.Bid != nil {
			return float64(*p.Bid), true
		}
	case "ask":
		if p.Ask != nil {
			return float64(*p.Ask), true
		}
	case "last":
		if p.LastTraded != nil {
			return float64(*p.LastTraded), true
		}
	default:
		if p.Bid != nil && p.Ask != nil {
			return (float64(*p.Bid) + float64(*p.Ask)) / 2, true
		}
	}
	return 0, false
}

func parseCandle(r *PriceRow, comp string) (*banexg.Kline, bool) {
	t, err := time.ParseInLocation(priceTimeFmt, r.SnapshotTimeUTC, time.UTC)
	if err != nil {
		return nil, false
	}
	o, ok1 := pick(r.OpenPrice, comp)
	h, ok2 := pick(r.HighPrice, comp)
	l, ok3 := pick(r.LowPrice, comp)
	c, ok4 := pick(r.ClosePrice, comp)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return nil, false
	}
	return &banexg.Kline{Time: t.UnixMilli(), Open: o, High: h, Low: l, Close: c, Volume: float64(r.LastTradedVolume)}, true
}

// FetchOHLCV reads candles (time = candle start, UTC). params[banexg.ParamPriceType] picks the component: mid (default),
// bid, ask or last. Volume is IG's tick count. Without since the newest `limit` candles are returned (default
// 500); with since the oldest ones up to until (default now). Every returned candle uses the account's weekly
// historical data allowance (10,000 points by default); the last candle may still be forming.
func (e *IG) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	res, ok := e.TimeFrames[timeframe]
	if !ok {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "ig does not support timeframe %q", timeframe)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	pName := utils.PopMapVal(args, banexg.ParamPriceType, "mid")
	comp, ok := priceComps[pName]
	if !ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid price %q, expect mid/bid/ask/last", pName)
	}
	if limit <= 0 {
		limit = defCandles
	}
	args["epic"], args["resolution"] = market.ID, res
	if since > 0 {
		if until <= 0 {
			until = e.MilliSeconds()
		}
		args["from"] = time.UnixMilli(since).UTC().Format(priceTimeFmt)
		args["to"] = time.UnixMilli(until).UTC().Format(priceTimeFmt)
		args["pageSize"] = pricePageSize
	} else {
		args["max"], args["pageSize"] = limit, 0 // newest points in one response
	}
	var klines []*banexg.Kline
	for page := 1; ; page++ {
		if since > 0 {
			args["pageNumber"] = page
		}
		var rsp struct {
			Prices   []PriceRow `json:"prices"`
			Metadata struct {
				Allowance struct {
					Remaining utils.Num `json:"remainingAllowance"`
				} `json:"allowance"`
				PageData struct {
					TotalPages int `json:"totalPages"`
				} `json:"pageData"`
			} `json:"metadata"`
		}
		if err = e.get(MethodPrices, args, &rsp); err != nil {
			return nil, err
		}
		if rem := float64(rsp.Metadata.Allowance.Remaining); rem > 0 && rem < 1000 {
			log.Warn("ig historical data allowance is low", zap.Float64("remaining", rem))
		}
		for i := range rsp.Prices {
			if k, ok := parseCandle(&rsp.Prices[i], comp); ok {
				klines = append(klines, k)
			}
		}
		if since <= 0 || page >= rsp.Metadata.PageData.TotalPages || len(klines) >= limit {
			break
		}
	}
	if len(klines) > limit {
		if since > 0 {
			klines = klines[:limit]
		} else {
			klines = klines[len(klines)-limit:]
		}
	}
	return klines, nil
}

// FetchOrderBook returns the dealing bid and offer as a one level book of unknown size: IG publishes no limit
// order book.
func (e *IG) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	markets, err := e.symbolMarkets([]string{symbol})
	if err != nil {
		return nil, err
	}
	quotes, err := e.fetchQuotes(markets, params)
	if err != nil {
		return nil, err
	}
	if len(quotes) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty market snapshot")
	}
	q := quotes[0]
	return banexg.NewQuoteBook(q.m.Symbol, q.bid, 0, q.ask, 0, e.MilliSeconds()), nil
}
