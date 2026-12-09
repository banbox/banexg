package webull

import (
	"slices"
	"sort"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Webull) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no snapshot for %s", symbol)
	}
	return tickers[0], nil
}

// FetchTickers builds tickers from market data snapshots. Symbols are required: Webull lists thousands of stocks.
func (e *Webull) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "webull FetchTickers needs symbols")
	}
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	byCat := map[string][]string{}
	var cats []string
	for _, m := range markets {
		cat := categoryOf(m)
		if _, ok := byCat[cat]; !ok {
			cats = append(cats, cat)
		}
		byCat[cat] = append(byCat[cat], m.ID)
	}
	byID := map[string]*banexg.Ticker{}
	for _, cat := range cats {
		for chunk := range slices.Chunk(byCat[cat], snapshotChunk) {
			args := utils.SafeParams(params)
			args["category"], args["symbols"] = cat, strings.Join(chunk, ",")
			rows, err := requestTo[[]Snapshot](e, "FetchTickers", MethodGetSnapshots, args)
			if err != nil {
				return nil, err
			}
			for i := range *rows {
				s := &(*rows)[i]
				byID[s.Symbol] = e.parseSnapshot(s)
			}
		}
	}
	res := make([]*banexg.Ticker, 0, len(markets))
	for _, m := range markets { // keep the request order
		if t := byID[m.ID]; t != nil {
			res = append(res, t)
		}
	}
	return res, nil
}

func (e *Webull) parseSnapshot(s *Snapshot) *banexg.Ticker {
	t := &banexg.Ticker{
		Symbol: e.SymbolByID(s.Symbol, ""), TimeStamp: e.MilliSeconds(),
		Bid: float64(s.Bid), BidVolume: float64(s.BidSize), Ask: float64(s.Ask), AskVolume: float64(s.AskSize),
		Open: float64(s.Open), High: float64(s.High), Low: float64(s.Low), Close: float64(s.Price), Last: float64(s.Price),
		BaseVolume: float64(s.Volume), PreviousClose: float64(s.PreClose),
	}
	if ms, err := s.LastTradeTime.Int64(); err == nil && ms > 0 {
		t.TimeStamp = ms
	} else if ms, err = s.QuoteTime.Int64(); err == nil && ms > 0 {
		t.TimeStamp = ms
	}
	if t.PreviousClose > 0 {
		t.Change = t.Last - t.PreviousClose
		t.Percentage = t.Change / t.PreviousClose * 100
	}
	return t
}

// FetchOrderBook returns the market depth. limit is the depth; US depth above 1 needs the Nasdaq TotalView
// subscription (the API answers 417 ILLEGAL_PARAMETER otherwise). limit<=0 leaves the depth to the API default.
func (e *Webull) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"], args["category"] = market.ID, categoryOf(market)
	if limit > 0 {
		args["depth"] = limit
	}
	d, err := requestTo[Depth](e, "FetchOrderBook", MethodGetDepth, args)
	if err != nil {
		return nil, err
	}
	ts, _ := d.QuoteTime.Int64()
	if ts <= 0 {
		ts = e.MilliSeconds()
	}
	side := func(isBuy bool, rows []DepthLevel) *banexg.OdBookSide {
		levels := make([][2]float64, 0, len(rows))
		for _, r := range rows {
			if r.Price > 0 {
				levels = append(levels, [2]float64{float64(r.Price), float64(r.Size)})
			}
		}
		sort.Slice(levels, func(i, j int) bool {
			if isBuy {
				return levels[i][0] > levels[j][0]
			}
			return levels[i][0] < levels[j][0]
		})
		return banexg.NewOdBookSide(isBuy, max(limit, len(levels)), levels)
	}
	return &banexg.OrderBook{
		Symbol: market.Symbol, TimeStamp: ts, Asks: side(false, d.Asks), Bids: side(true, d.Bids),
		Limit: max(limit, len(d.Asks), len(d.Bids)),
	}, nil
}

// FetchOHLCV returns bars of a stock, ascending. Webull serves unadjusted minute bars but forward-adjusted
// daily and larger bars (no raw daily bars exist), so without params[banexg.ParamAdjust] a daily request returns
// the forward-adjusted series. An explicit ParamAdjust is checked against what the source can give: AdjNone only
// for minute bars, AdjPre only for daily and larger bars, AdjPost never.
// Without since and limit the latest 200 bars are returned. params["until"] (ms) bounds the end;
// params[banexg.ParamSession] (US only) selects the sessions, the API default is the regular one.
func (e *Webull) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	span, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	daily := !strings.HasPrefix(span, "M") || span == "M"
	if adjust, set := args[banexg.ParamAdjust]; set {
		delete(args, banexg.ParamAdjust)
		switch adjust {
		case banexg.AdjNone:
			if daily {
				return nil, errs.NewMsg(errs.CodeNotSupport, "webull daily bars are always forward-adjusted, raw prices are not available")
			}
		case banexg.AdjPre:
			if !daily {
				return nil, errs.NewMsg(errs.CodeNotSupport, "webull minute bars are unadjusted, forward adjustment is not available")
			}
		case banexg.AdjPost:
			return nil, errs.NewMsg(errs.CodeNotSupport, "webull does not provide backward-adjusted bars")
		default:
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid adjust %q", adjust)
		}
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	session := utils.PopMapVal(args, banexg.ParamSession, "")
	sessions := barSessions[session]
	if session != "" && sessions == "" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid %s %q", banexg.ParamSession, session)
	}
	if since <= 0 && limit <= 0 {
		limit = defBarsLimit
	}
	maxCount := barsChunk
	if span == "M1" {
		maxCount = 1650
	}
	body := map[string]interface{}{"symbols": []string{market.ID}, "category": categoryOf(market), "timespan": span}
	if sessions != "" {
		body["trading_sessions"] = sessions
	}
	if since > 0 {
		body["start_time"] = since
	}
	// The API returns the most recent `count` bars before end_time: page backwards from the end.
	var res []*banexg.Kline
	seen := map[int64]bool{}
	for {
		count := maxCount
		if since <= 0 {
			count = min(limit-len(res), maxCount)
		}
		body["count"] = count
		if until > 0 {
			body["end_time"] = until
		}
		rsp, err := requestTo[BarsResp](e, "FetchOHLCV", MethodPostBars, utils.SafeParams(body))
		if err != nil {
			return nil, err
		}
		var page []*banexg.Kline
		for _, r := range rsp.Result {
			for _, b := range r.Result {
				page = append(page, &banexg.Kline{Time: parseTime(b.Time), Open: float64(b.Open), High: float64(b.High),
					Low: float64(b.Low), Close: float64(b.Close), Volume: float64(b.Volume)})
			}
		}
		sort.Slice(page, func(i, j int) bool { return page[i].Time < page[j].Time })
		added := 0
		for _, k := range page {
			if k.Time > 0 && !seen[k.Time] {
				seen[k.Time] = true
				res = append(res, k)
				added++
			}
		}
		if added == 0 || len(page) < count || since > 0 && page[0].Time <= since || since <= 0 && len(res) >= limit {
			break
		}
		until = page[0].Time - 1
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	if since > 0 {
		res = slices.DeleteFunc(res, func(k *banexg.Kline) bool { return k.Time < since })
		if limit > 0 && len(res) > limit {
			res = res[:limit]
		}
	} else if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
