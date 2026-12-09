package tradovate

import (
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const defBars = 500

func chartDesc(tf string) (map[string]interface{}, *errs.Error) {
	size, ok := timeFrames[tf]
	if !ok {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "tradovate does not support timeframe %q", tf)
	}
	n, _ := strconv.Atoi(size)
	kind := "MinuteBar"
	if tf == "1d" {
		kind = "DailyBar"
	}
	return map[string]interface{}{"underlyingType": kind, "elementSize": n, "elementSizeUnit": "UnderlyingUnits",
		"withHistogram": false}, nil
}

func barKline(b *bar) *banexg.Kline {
	return &banexg.Kline{Time: ts(b.Timestamp), Open: b.Open, High: b.High, Low: b.Low, Close: b.Close,
		Volume: b.UpVolume + b.DownVolume}
}

func (st *quoteState) price(keys ...string) float64 {
	for _, k := range keys {
		if e, ok := st.entries[k]; ok && e.Price != 0 {
			return e.Price
		}
	}
	return 0
}

func tickerOf(m *banexg.Market, st *quoteState) *banexg.Ticker {
	bid, ask, last := st.entries["Bid"], st.entries["Offer"], st.price("Trade")
	return &banexg.Ticker{Symbol: m.Symbol, TimeStamp: st.ts, Bid: bid.Price, BidVolume: bid.Size, Ask: ask.Price, AskVolume: ask.Size,
		High: st.price("HighPrice"), Low: st.price("LowPrice"), Open: st.price("OpeningPrice", "OpenPrice"),
		Last: last, Close: last, BaseVolume: st.entries["TotalTradeVolume"].Size, OpenInterest: st.entries["OpenInterest"].Size,
		Settle: st.price("SettlementPrice")}
}

func (e *Tradovate) tickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols are required: there is no all-contract quote snapshot")
	}
	markets, err := e.marketsOf(symbols)
	if err != nil {
		return nil, err
	}
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	quotes, err := a.getQuotes(markets)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(markets))
	for _, m := range markets {
		if q := quotes[contractID(m)]; q != nil {
			res = append(res, tickerOf(m, q))
		}
	}
	return res, nil
}

// FetchTicker takes a quote snapshot over the market data socket (a temporary subscription). It fails when no
// quote arrives (closed market or no market data subscription on the account).
func (e *Tradovate) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	list, err := e.tickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeMarketUnavailable, "no quote for %s (market closed or no market data subscription)", symbol)
	}
	return list[0], nil
}

// FetchTickers returns the tickers of the given symbols (required); symbols without a quote are omitted.
func (e *Tradovate) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	return e.tickers(symbols, params)
}

// FetchOrderBook returns a DOM snapshot (a temporary subscription), at most limit levels per side (0: all).
func (e *Tradovate) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	markets, err := e.marketsOf([]string{symbol})
	if err != nil {
		return nil, err
	}
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	d, err := a.getBook(markets[0])
	if err != nil {
		return nil, err
	}
	return d.book(symbol, limit), nil
}

// FetchOHLCV reads bars over the market data socket. Without since the newest limit bars (default 500) up to
// params[until] are returned; with since the bars from since (limit counting from the oldest). The last bar may
// still be forming.
func (e *Tradovate) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	desc, err := chartDesc(timeframe)
	if err != nil {
		return nil, err
	}
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	a, err := e.acctOf(args)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defBars
	}
	tr := map[string]interface{}{"asMuchAsElements": limit}
	if since > 0 {
		until := time.Now().UnixMilli()
		if v, ok := args[banexg.ParamUntil].(int64); ok && v > 0 {
			until = v
		}
		tr = map[string]interface{}{"closestTimestamp": fmtTime(until), "asFarAsTimestamp": fmtTime(since)}
	}
	var mu sync.Mutex
	var bars []bar
	done := make(chan struct{})
	var once sync.Once
	cons := func(p *chartPacket) {
		mu.Lock()
		bars = append(bars, p.Bars...)
		mu.Unlock()
		if p.EOH {
			once.Do(func() { close(done) })
		}
	}
	id, err := a.subChart(map[string]interface{}{"symbol": contractID(m), "chartDescription": desc, "timeRange": tr}, cons)
	if err != nil {
		return nil, err
	}
	defer a.unsubChart(id)
	select {
	case <-done:
	case <-time.After(e.tm.call):
		return nil, errs.NewMsg(errs.CodeTimeout, "tradovate chart history did not complete for %s", symbol)
	}
	mu.Lock()
	defer mu.Unlock()
	byTime := make(map[int64]*banexg.Kline, len(bars))
	for i := range bars {
		k := barKline(&bars[i])
		byTime[k.Time] = k // a later packet (realtime) overrides the same bar
	}
	res := make([]*banexg.Kline, 0, len(byTime))
	for _, k := range byTime {
		if k.Time >= since {
			res = append(res, k)
		}
	}
	slices.SortFunc(res, func(x, y *banexg.Kline) int { return int(x.Time - y.Time) })
	if len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}
