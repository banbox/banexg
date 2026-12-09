package massive

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	snapshotChunk = 250   // tickers per snapshot request (the list goes into the query string)
	aggsPageMax   = 50000 // maximum base aggregates per page
	defBarsLimit  = 100
	nsPerMs       = 1e6
)

func (e *Massive) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args := banexg.AccParams(params, "ticker", idOf(symbol))
	content, err := e.CallApi("FetchTicker", MethodGetSnapshot, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Ticker json.RawMessage `json:"ticker"`
	}
	if err = utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return nil, err
	}
	s, info, err := utils.DecodeItem[Snapshot](rsp.Ticker)
	if err != nil {
		return nil, err
	}
	return e.parseSnapshot(idOf(symbol), s, info), nil
}

// FetchTickers builds tickers from snapshots; without symbols the whole market (about 10,000 stocks, OTC excluded)
// comes back in one request.
func (e *Massive) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	ids := make([]string, len(symbols))
	for i, sym := range symbols {
		ids[i] = idOf(sym)
	}
	if len(ids) == 0 {
		ids = []string{""}
	}
	var res []*banexg.Ticker
	for chunk := range slices.Chunk(ids, snapshotChunk) {
		args := banexg.AccParams(params)
		if chunk[0] != "" {
			args["tickers"] = strings.Join(chunk, ",")
		}
		content, err := e.CallApi("FetchTickers", MethodGetSnapshots, args)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Tickers []json.RawMessage `json:"tickers"`
		}
		if err = utils.UnmarshalTo([]byte(content), &rsp); err != nil {
			return nil, err
		}
		snaps, infos, err := utils.DecodeRows[Snapshot](rsp.Tickers)
		if err != nil {
			return nil, err
		}
		for i, s := range snaps {
			res = append(res, e.parseSnapshot(s.Ticker, s, infos[i]))
		}
	}
	return res, nil
}

// parseSnapshot builds a ticker. Before the first trade of the day (the snapshot is cleared at 9 PM ET) the day
// bar is empty and the last trade or the minute bar gives the price.
func (e *Massive) parseSnapshot(id string, s *Snapshot, info *banexg.Info) *banexg.Ticker {
	t := &banexg.Ticker{Symbol: symbolOf(id), TimeStamp: e.MilliSeconds(), Info: info}
	if q := s.LastQuote; q != nil {
		t.Bid, t.BidVolume, t.Ask, t.AskVolume = float64(q.Bp), float64(q.Bs), float64(q.P), float64(q.S)
	}
	if d := s.Day; d != nil && d.C > 0 {
		t.Open, t.High, t.Low, t.Close, t.Last = float64(d.O), float64(d.H), float64(d.L), float64(d.C), float64(d.C)
		t.BaseVolume, t.QuoteVolume, t.Vwap = float64(d.V), float64(d.V*d.Vw), float64(d.Vw)
	} else if m := s.Min; m != nil {
		t.Last = float64(m.C)
	}
	if tr := s.LastTrade; tr != nil && tr.P > 0 {
		t.Last = float64(tr.P)
	}
	if s.Updated > 0 {
		t.TimeStamp = int64(s.Updated / nsPerMs)
	}
	if p := s.PrevDay; p != nil && p.C > 0 {
		t.PreviousClose = float64(p.C)
		t.Change = float64(s.TodaysChange)
		t.Percentage = float64(s.TodaysChangePerc)
		if t.Change == 0 && t.Last > 0 {
			t.Change = t.Last - t.PreviousClose
			t.Percentage = t.Change / t.PreviousClose * 100
		}
	}
	return t
}

// FetchOrderBook returns the top of book (NBBO) from the last quote endpoint (Advanced plan or above): Massive has no depth data for stocks.
func (e *Massive) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	content, err := e.CallApi("FetchOrderBook", MethodGetLastQuote, banexg.AccParams(params, "ticker", idOf(symbol)))
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Results *SnapQuote `json:"results"`
	}
	if err = utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return nil, err
	}
	if rsp.Results == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	return banexg.NewQuoteBook(symbolOf(idOf(symbol)), float64(rsp.Results.Bp), float64(rsp.Results.Bs),
		float64(rsp.Results.P), float64(rsp.Results.S), quoteTS(int64(rsp.Results.T/nsPerMs), e.MilliSeconds())), nil
}

// quoteTS is ts, or fallbackTS when the quote has none.
func quoteTS(ts, fallbackTS int64) int64 {
	if ts == 0 {
		return fallbackTS
	}
	return ts
}

// FetchOHLCV returns bars of a stock in ascending order. Without since the latest limit bars are returned
// (default 100); params["until"] (ms) bounds the end. Intraday bars cover the overnight, pre-market, regular and
// after-hours sessions; bars without a qualifying trade are not emitted. Day and longer bars are stamped 00:00 ET
// of their trade date (Massive stamps them 9 PM ET of the evening before from 2026-12-07 on).
//
// Prices are raw by default. Massive's own "adjusted" switch only handles splits, so params[banexg.ParamAdjust]
// (AdjPre / AdjPost) is computed locally from splits and dividends over raw bars; see adjustKlines.
func (e *Massive) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args := utils.SafeParams(params)
	mult, span, intraday, err := tfToSpan(timeframe)
	if err != nil {
		return nil, err
	}
	adjust, err := banexg.PopAdjust(args)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if since <= 0 && limit <= 0 { // also with only until: else the whole history up to it is paged
		limit = defBarsLimit
	}
	latest := since <= 0 && limit > 0 // newest `limit` bars: page backwards from the end
	now := e.MilliSeconds()
	var from, to interface{} = firstDay, banexg.DateStr(now+24*3600*1000, banexg.NYLoc)
	if intraday {
		to = now
	}
	if since > 0 {
		from = banexg.DateStr(since, banexg.NYLoc)
		if intraday {
			from = since
		}
	}
	if until > 0 {
		to = banexg.DateStr(until, banexg.NYLoc)
		if intraday {
			to = until
		}
	}
	req := banexg.AccParams(args, "ticker", idOf(symbol), "multiplier", mult, "timespan", span, "from", from, "to", to,
		"adjusted", false, "sort", "asc", "limit", aggsPageMax)
	if latest {
		req["sort"] = "desc"
	}
	var res []*banexg.Kline
	err = e.pages("FetchOHLCV", MethodGetAggs, req, func(rows []json.RawMessage) (bool, *errs.Error) {
		for _, row := range rows {
			var a Agg
			if err := utils.UnmarshalTo(row, &a); err != nil {
				return true, err
			}
			res = append(res, aggToKline(&a, intraday))
		}
		return limit > 0 && len(res) >= limit, nil
	})
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	if latest {
		slices.Reverse(res)
	}
	if adjust == banexg.AdjNone || len(res) == 0 {
		return res, nil
	}
	return e.adjustKlines(symbol, res, adjust)
}

func aggToKline(a *Agg, intraday bool) *banexg.Kline {
	ts := a.T
	if !intraday {
		ts = dayBarTime(ts)
	}
	return &banexg.Kline{Time: ts, Open: float64(a.O), High: float64(a.H), Low: float64(a.L), Close: float64(a.C),
		Volume: float64(a.V), Quote: float64(a.V * a.Vw), TradeNum: int64(a.N)}
}

// adjustKlines adjusts raw bars with the splits and dividends of the covered range through the root helpers.
// The reference is the range itself (AdjPre keeps the latest returned bar, AdjPost the earliest), and an action
// needs a bar before its ex-date inside the range to take effect. A trade date begins with the overnight session
// of the evening before, so the actions take effect from tradeDayStart of their ex-date.
func (e *Massive) adjustKlines(symbol string, klines []*banexg.Kline, mode string) ([]*banexg.Kline, *errs.Error) {
	lastTime := klines[len(klines)-1].Time
	actions, err := e.FetchCorpActions(symbol, klines[0].Time, lastTime+24*3600*1000, nil)
	if err != nil {
		return nil, err
	}
	var effective []*banexg.CorpAction
	for _, a := range actions {
		c := *a
		if c.ExTime = tradeDayStart(banexg.DateStr(a.ExTime, banexg.NYLoc)); c.ExTime <= lastTime {
			effective = append(effective, &c)
		}
	}
	return banexg.ApplyAdjust(klines, banexg.AdjFactorsFromActions(klines, effective), mode), nil
}
