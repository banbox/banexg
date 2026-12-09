package alpaca

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	snapshotChunk = 200   // symbols per snapshot request
	barsPageMax   = 10000 // maximum bars per page
	defBarsLimit  = 100
)

func (e *Alpaca) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no snapshot for %s", symbol)
	}
	return tickers[0], nil
}

// FetchTickers builds tickers from market data snapshots. Symbols are required: Alpaca lists thousands of stocks.
func (e *Alpaca) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "alpaca FetchTickers needs symbols")
	}
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Ticker
	for chunk := range slices.Chunk(marketIDs(markets), snapshotChunk) {
		args := e.dataArgs(utils.SafeParams(params))
		args["symbols"] = strings.Join(chunk, ",")
		raw, err := e.RequestData("FetchTickers", MethodGetSnapshots, args)
		if err != nil {
			return nil, err
		}
		snaps, infos, err := decodeMap[Snapshot](raw)
		if err != nil {
			return nil, err
		}
		for _, id := range chunk { // keep the request order
			if s := snaps[id]; s != nil {
				res = append(res, e.parseSnapshot(id, s, infos[id]))
			}
		}
	}
	return res, nil
}

func (e *Alpaca) parseSnapshot(id string, s *Snapshot, info *banexg.Info) *banexg.Ticker {
	t := &banexg.Ticker{Symbol: e.SymbolByID(id, ""), TimeStamp: e.MilliSeconds(), Info: info}
	if q := s.LatestQuote; q != nil {
		t.Bid, t.BidVolume, t.Ask, t.AskVolume = float64(q.Bp), float64(q.Bs), float64(q.Ap), float64(q.As)
	}
	if d := s.DailyBar; d != nil {
		t.Open, t.High, t.Low, t.Close, t.Last = float64(d.O), float64(d.H), float64(d.L), float64(d.C), float64(d.C)
		t.BaseVolume, t.QuoteVolume, t.Vwap = float64(d.V), float64(d.V*d.Vw), float64(d.Vw)
	}
	if tr := s.LatestTrade; tr != nil {
		t.Last = float64(tr.P)
		if ts := utils.ParseTimeMs(tr.T); ts > 0 {
			t.TimeStamp = ts
		}
	}
	if p := s.PrevDailyBar; p != nil && p.C > 0 {
		t.PreviousClose = float64(p.C)
		t.Change = t.Last - t.PreviousClose
		t.Percentage = t.Change / t.PreviousClose * 100
	}
	return t
}

// FetchOrderBook returns the top of book (NBBO) from the latest quote: Alpaca has no depth data for stocks.
func (e *Alpaca) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args = e.dataArgs(args)
	args["symbols"] = market.ID
	raw, err := e.RequestData("FetchOrderBook", MethodGetLastQuotes, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Quotes map[string]*Quote `json:"quotes"`
	}
	if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	q := rsp.Quotes[market.ID]
	if q == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	return banexg.NewQuoteBook(market.Symbol, float64(q.Bp), float64(q.Bs), float64(q.Ap), float64(q.As), quoteTS(q, e.MilliSeconds())), nil
}

// quoteTS is the time of a quote in ms, fallbackTS when it has none.
func quoteTS(q *Quote, fallbackTS int64) int64 {
	if ts := utils.ParseTimeMs(q.T); ts != 0 {
		return ts
	}
	return fallbackTS
}

// FetchOHLCV returns bars of a stock. Prices are raw by default; params[banexg.ParamAdjust] selects:
//   - AdjPre: served by Alpaca (adjustment=all: splits, dividends and spin-offs, latest price unchanged)
//   - AdjPost: raw bars adjusted locally from corporate actions (Alpaca cannot anchor on the earliest bar);
//     only splits, stock and cash dividends are applied, and the reference is the earliest returned bar.
//
// Without since and limit the latest 100 bars are returned. params["until"] (ms) bounds the end, params["feed"] the data feed.
func (e *Alpaca) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tf, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	adjust, err := banexg.PopAdjust(args)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if adjust == banexg.AdjPre {
		args["adjustment"] = "all"
	}
	klines, err := e.fetchBars(market, tf, since, until, limit, e.dataArgs(args))
	if err != nil || adjust != banexg.AdjPost || len(klines) == 0 {
		return klines, err
	}
	actions, err := e.FetchCorpActions(symbol, klines[0].Time, klines[len(klines)-1].Time, nil)
	if err != nil {
		return nil, err
	}
	return banexg.ApplyAdjust(klines, banexg.AdjFactorsFromActions(klines, actions), banexg.AdjPost), nil
}

func (e *Alpaca) fetchBars(market *banexg.Market, tf string, since, until int64, limit int, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	if since <= 0 && until <= 0 && limit <= 0 {
		limit = defBarsLimit
	}
	latest := since <= 0 && limit > 0 // newest `limit` bars: page backwards from the end
	args["symbol"], args["timeframe"] = market.ID, tf
	args["start"] = firstDay
	if since > 0 {
		args["start"] = utils.ISO8601(since)
	}
	if until > 0 {
		args["end"] = utils.ISO8601(until)
	}
	args["sort"] = "asc"
	if latest {
		args["sort"] = "desc"
	}
	var res []*banexg.Kline
	for {
		args["limit"] = barsPageMax
		if limit > 0 {
			args["limit"] = min(limit-len(res), barsPageMax)
		}
		raw, err := e.RequestData("FetchOHLCV", MethodGetBars, args)
		if err != nil {
			return nil, err
		}
		var rsp BarsResp
		if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err_)
		}
		for i := range rsp.Bars {
			res = append(res, barToKline(&rsp.Bars[i]))
		}
		if rsp.NextPageToken == "" || limit > 0 && len(res) >= limit {
			break
		}
		args["page_token"] = rsp.NextPageToken
	}
	if latest {
		slices.Reverse(res)
	}
	return res, nil
}

func barToKline(b *Bar) *banexg.Kline {
	return &banexg.Kline{Time: utils.ParseTimeMs(b.T), Open: float64(b.O), High: float64(b.H), Low: float64(b.L),
		Close: float64(b.C), Volume: float64(b.V), Quote: float64(b.V * b.Vw), TradeNum: int64(b.N)}
}
