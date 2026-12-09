package zerodha

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	quoteMax     = 500 // instruments per /quote request
	bookDepth    = 5
	defBarsLimit = 100
	maxWindows   = 40 // historical requests of one FetchOHLCV
)

func (e *Zerodha) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	return tickers[0], nil
}

// quotes requests the full quotes of markets (by Kite instrument key), in chunks of the API limit.
func (e *Zerodha) quotes(caller string, markets []*banexg.Market, params map[string]interface{}) (map[string]*quoteRow, map[string]*banexg.Info, *errs.Error) {
	rows := make(map[string]*quoteRow, len(markets))
	infos := make(map[string]*banexg.Info, len(markets))
	for i := 0; i < len(markets); i += quoteMax {
		keys := make([]string, 0, quoteMax)
		for _, m := range markets[i:min(i+quoteMax, len(markets))] {
			keys = append(keys, m.ID)
		}
		data, err := e.RequestData(caller, MethodQuote, banexg.AccParams(params, "i", keys))
		if err != nil {
			return nil, nil, err
		}
		var raw map[string]json.RawMessage
		if err = utils.UnmarshalTo(data, &raw); err != nil {
			return nil, nil, err
		}
		for key, item := range raw { // instruments without data are absent
			row, info, err := utils.DecodeItem[quoteRow](item)
			if err != nil {
				return nil, nil, err
			}
			rows[key], infos[key] = row, info
		}
	}
	return rows, infos, nil
}

// FetchTickers returns the quotes of the symbols; symbols the exchange has no quote for are left out. The change is
// computed from the previous close, as the net_change field of the API stays 0 outside the session.
func (e *Zerodha) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "zerodha FetchTickers needs symbols")
	}
	markets := make([]*banexg.Market, len(symbols))
	for i, sym := range symbols {
		m, err := e.marketOf(sym)
		if err != nil {
			return nil, err
		}
		markets[i] = m
	}
	rows, infos, err := e.quotes("FetchTickers", markets, params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(markets))
	for _, m := range markets {
		if row := rows[m.ID]; row != nil {
			res = append(res, e.parseQuote(m, row, infos[m.ID]))
		}
	}
	return res, nil
}

func (e *Zerodha) parseQuote(m *banexg.Market, q *quoteRow, info *banexg.Info) *banexg.Ticker {
	last, prev := float64(q.LastPrice), float64(q.Ohlc.Close)
	ts := parseIST(q.Timestamp)
	if ts == 0 {
		ts = e.MilliSeconds()
	}
	t := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: ts, Info: info, Open: float64(q.Ohlc.Open), High: float64(q.Ohlc.High),
		Low: float64(q.Ohlc.Low), Close: last, Last: last, PreviousClose: prev, Vwap: float64(q.AvgPrice),
		BaseVolume: float64(q.Volume) / lotOf(m), OpenInterest: float64(q.OI) / lotOf(m),
		UpperLimit: float64(q.Upper), LowerLimit: float64(q.Lower),
	}
	if prev > 0 {
		t.Change = last - prev
		t.Percentage = t.Change / prev * 100
	}
	if len(q.Depth.Buy) > 0 {
		t.Bid, t.BidVolume = float64(q.Depth.Buy[0].Price), float64(q.Depth.Buy[0].Quantity)/lotOf(m)
	}
	if len(q.Depth.Sell) > 0 {
		t.Ask, t.AskVolume = float64(q.Depth.Sell[0].Price), float64(q.Depth.Sell[0].Quantity)/lotOf(m)
	}
	return t
}

// FetchOrderBook returns the 5 level book of the quote API. Quantities of derivatives are converted to lots.
func (e *Zerodha) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, _, err := e.quotes("FetchOrderBook", []*banexg.Market{m}, args)
	if err != nil {
		return nil, err
	}
	q := rows[m.ID]
	if q == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	ts := parseIST(q.Timestamp)
	if ts == 0 {
		ts = e.MilliSeconds()
	}
	depth := bookDepth
	if limit > 0 {
		depth = min(limit, bookDepth)
	}
	side := func(rows []depthRow) [][2]float64 {
		var res [][2]float64
		for _, r := range rows[:min(len(rows), depth)] {
			if r.Price > 0 {
				res = append(res, [2]float64{float64(r.Price), float64(r.Quantity) / lotOf(m)})
			}
		}
		return res
	}
	return newBook(m.Symbol, ts, depth, side(q.Depth.Sell), side(q.Depth.Buy)), nil
}

// newBook builds a book snapshot; the object is never modified after it is handed out.
func newBook(symbol string, ts int64, limit int, asks, bids [][2]float64) *banexg.OrderBook {
	return banexg.NewOrderBook(symbol, ts, 0, asks, bids, 0, limit)
}

// FetchOHLCV returns bars ascending: 1m, 3m, 5m, 10m, 15m, 30m, 60m (1h) and 1d, raw prices. Without since the latest
// limit bars (default 100) are returned; params["until"] (ms) bounds the end. The API caps the span of a request per
// interval, so long ranges are fetched in windows.
func (e *Zerodha) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	iv, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	if adj, err := banexg.PopAdjust(args); err != nil {
		return nil, err
	} else if adj != banexg.AdjNone {
		return nil, errs.NewMsg(errs.CodeNotSupport, "zerodha candles are raw prices only")
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if until <= 0 {
		until = e.MilliSeconds()
	}
	if since <= 0 && limit <= 0 {
		limit = defBarsLimit
	}
	span := maxDays[iv] * dayMS
	var bars []*banexg.Kline
	if since > 0 { // forward from since
		for from, n := since, 0; from < until && n < maxWindows; n++ {
			to := min(from+span, until)
			part, err := e.candles(m, iv, from, to, args)
			if err != nil {
				return nil, err
			}
			bars = append(bars, part...)
			if limit > 0 && len(bars) >= limit {
				break
			}
			from = to + 1
		}
	} else { // backward from until
		for to, n := until, 0; n < maxWindows && len(bars) < limit; n++ {
			part, err := e.candles(m, iv, to-span, to, args)
			if err != nil {
				return nil, err
			}
			if len(part) == 0 {
				break
			}
			bars = append(part, bars...)
			to = to - span - 1
		}
	}
	sort.Slice(bars, func(i, j int) bool { return bars[i].Time < bars[j].Time })
	bars = dedupe(bars)
	if limit > 0 && len(bars) > limit {
		if since > 0 {
			return bars[:limit], nil
		}
		return bars[len(bars)-limit:], nil
	}
	return bars, nil
}

// candles requests one window [from, to] (unix ms) of candles.
func (e *Zerodha) candles(m *banexg.Market, iv string, from, to int64, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	data, err := e.RequestData("FetchOHLCV", MethodHistorical, banexg.AccParams(args, "token", token(m), "interval", iv,
		"from", fmtIST(from), "to", fmtIST(to), "continuous", 0, "oi", 0))
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Candles [][]json.RawMessage `json:"candles"`
	}
	if err = utils.UnmarshalTo(data, &rsp); err != nil {
		return nil, err
	}
	lot := lotOf(m)
	res := make([]*banexg.Kline, 0, len(rsp.Candles))
	for _, c := range rsp.Candles {
		if len(c) < 6 {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "candle has %d fields", len(c))
		}
		var ts string
		var v [5]float64
		if json.Unmarshal(c[0], &ts) != nil {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "invalid candle time %s", c[0])
		}
		for i := range v {
			if json.Unmarshal(c[i+1], &v[i]) != nil {
				return nil, errs.NewMsg(errs.CodeInvalidResponse, "invalid candle value %s", c[i+1])
			}
		}
		t, perr := time.Parse(layoutCandle, ts)
		if perr != nil {
			return nil, errs.New(errs.CodeInvalidResponse, perr)
		}
		res = append(res, &banexg.Kline{Time: t.UnixMilli(), Open: v[0], High: v[1], Low: v[2], Close: v[3], Volume: v[4] / lot})
	}
	return res, nil
}

// dedupe drops repeated bars of the same time from ascending bars (window borders can overlap).
func dedupe(bars []*banexg.Kline) []*banexg.Kline {
	res := bars[:0]
	for i, b := range bars {
		if i == 0 || b.Time != bars[i-1].Time {
			res = append(res, b)
		}
	}
	return res
}
