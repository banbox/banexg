package ctrader

import (
	"math"
	"slices"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// quoteTicker builds a ticker from the top of book; last/close are the mid price because there are no trades.
func quoteTicker(symbol string, q quote) *banexg.Ticker {
	mid := (q.bid + q.ask) / 2
	t := &banexg.Ticker{Symbol: symbol, TimeStamp: q.ts, Bid: q.bid, Ask: q.ask, Last: mid, Close: mid, Average: mid,
		PreviousClose: q.sessionClose}
	if q.sessionClose > 0 && mid > 0 {
		t.Change = mid - q.sessionClose
		t.Percentage = t.Change / q.sessionClose * 100
	}
	return t
}

func (e *CTrader) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeMarketUnavailable, "no quote for %s (market closed?)", symbol)
	}
	return tickers[0], nil
}

// FetchTickers returns the current bid/ask of the symbols (every active market when none is given). There is no
// quote request in the Open API: a temporary spot subscription delivers the quote. Symbols without a quote
// within 5 seconds are left out.
func (e *CTrader) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	if len(symbols) == 0 {
		markets = e.activeMarkets()
	}
	s, err := e.sessOf(params)
	if err != nil {
		return nil, err
	}
	quotes, err := s.getQuotes(marketIDs(markets))
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(markets))
	for _, m := range markets {
		if q, ok := quotes[marketID(m)]; ok {
			res = append(res, quoteTicker(m.Symbol, q))
		}
	}
	return res, nil
}

// FetchOrderBook returns the top of book (one bid, one ask) as a snapshot; depth comes with WatchOrderBooks.
func (e *CTrader) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	t, err := e.FetchTicker(symbol, params)
	if err != nil {
		return nil, err
	}
	return banexg.NewQuoteBook(t.Symbol, t.Bid, 0, t.Ask, 0, t.TimeStamp), nil
}

// barOf converts a trendbar: open, close and high are encoded as distances above the low.
func barOf(tb *Trendbar) *banexg.Kline {
	return &banexg.Kline{Time: tb.UtcTimestamp * 60000, Open: px(tb.Low + tb.DeltaOpen), High: px(tb.Low + tb.DeltaHigh),
		Low: px(tb.Low), Close: px(tb.Low + tb.DeltaClose), Volume: float64(tb.Volume)}
}

// FetchOHLCV reads trendbars (mid... the broker's bid based candles). Volume is the tick count. Without since the
// newest `limit` bars (default 500) before params[until] (default now) are returned; with since the bars from
// since, limit counting from the oldest. The last bar may still be forming. Limited to 5 requests per second.
func (e *CTrader) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	period, ok := periods[timeframe]
	if !ok {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "ctrader does not support timeframe %q", timeframe)
	}
	until := int64(utils.PopMapVal(args, banexg.ParamUntil, 0.0))
	if until <= 0 {
		until = e.MilliSeconds()
	}
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	tfMS := tfMillis(timeframe)
	var res []*banexg.Kline
	from := since
	for {
		body := map[string]interface{}{"symbolId": marketID(market), "period": period, "toTimestamp": until}
		if from > 0 {
			body["fromTimestamp"] = from
		} else {
			body["count"] = max(limit, 500)
		}
		var rsp struct {
			Trendbar []Trendbar `json:"trendbar"`
			HasMore  bool       `json:"hasMore"`
		}
		if err = s.call(ptTrendbarsReq, body, &rsp); err != nil {
			return nil, err
		}
		for i := range rsp.Trendbar {
			res = append(res, barOf(&rsp.Trendbar[i]))
		}
		if !rsp.HasMore || len(rsp.Trendbar) == 0 || from <= 0 || limit > 0 && len(res) >= limit {
			break
		}
		slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
		from = res[len(res)-1].Time + tfMS
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	return utils.Clip(res, since <= 0, limit), nil
}

// swapAnnual converts a symbol swap value to an annual fraction of the position value (positive: the account
// receives). PERCENTAGE swaps are annual percents already; PIPS and POINTS swaps are price distances charged
// per swap period (default daily), so the price turns them into a fraction.
func swapAnnual(sym *Symbol, v float64, price float64) (float64, bool) {
	switch int(sym.SwapCalculationType) {
	case swapPercent:
		return v / 100, true
	case swapPips, swapPoints:
		if price <= 0 {
			return 0, false
		}
		size := pipSize(sym)
		if int(sym.SwapCalculationType) == swapPoints {
			size = math.Pow10(-sym.Digits)
		}
		perDay := 1.0
		if sym.SwapPeriod > 0 {
			perDay = 24 / float64(sym.SwapPeriod)
		}
		return v * size * perDay * 365 / price, true
	}
	return 0, false
}

// FetchSwapRates returns the overnight swap of symbols (all active markets when none is given) as annual fractions
// of the position value (0.05 = 5%, negative is a charge, as the broker publishes it). Pips/points based swaps
// need the current price; the raw broker values and the calculation type are kept in Info.
func (e *CTrader) FetchSwapRates(symbols []string, params map[string]interface{}) ([]*banexg.SwapRate, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	if len(symbols) == 0 {
		markets = e.activeMarkets()
	}
	syms := make([]*Symbol, len(markets))
	var need []int64
	for i, m := range markets {
		if syms[i], err = symOf(m); err != nil {
			return nil, err
		}
		if t := int(syms[i].SwapCalculationType); (t == swapPips || t == swapPoints) && (syms[i].SwapLong != 0 || syms[i].SwapShort != 0) {
			need = append(need, marketID(m))
		}
	}
	var quotes map[int64]quote
	if len(need) > 0 {
		s, err := e.sessOf(params)
		if err != nil {
			return nil, err
		}
		if quotes, err = s.getQuotes(need); err != nil {
			return nil, err
		}
	}
	now := time.Now().UnixMilli()
	res := make([]*banexg.SwapRate, len(markets))
	for i, m := range markets {
		sym := syms[i]
		q := quotes[marketID(m)]
		long, _ := swapAnnual(sym, sym.SwapLong, (q.bid+q.ask)/2)
		short, _ := swapAnnual(sym, sym.SwapShort, (q.bid+q.ask)/2)
		res[i] = &banexg.SwapRate{Symbol: m.Symbol, Long: long, Short: short, Time: now, Info: banexg.InfoOf(map[string]interface{}{
			"swapLong": sym.SwapLong, "swapShort": sym.SwapShort, "swapCalculationType": int(sym.SwapCalculationType),
			"swapPeriod": sym.SwapPeriod, "swapRollover3Days": int(sym.SwapRollover3Days)})}
	}
	return res, nil
}
