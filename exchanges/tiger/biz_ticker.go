package tiger

import (
	"slices"
	"sort"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Tiger) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	return tickers[0], nil
}

// FetchTickers builds tickers from quote_real_time. Symbols are required.
func (e *Tiger) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "tiger FetchTickers needs symbols")
	}
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(markets))
	for i, m := range markets {
		ids[i] = m.ID
	}
	byID := map[string]*banexg.Ticker{}
	for chunk := range slices.Chunk(ids, briefChunk) {
		args, err := e.quoteParams(params)
		if err != nil {
			return nil, err
		}
		args["symbols"] = chunk
		rows, err := requestTo[[]Brief](e, "FetchTickers", MethodBrief, args)
		if err != nil {
			return nil, err
		}
		for i := range *rows {
			b := &(*rows)[i]
			byID[b.Symbol] = e.parseBrief(b, markets)
		}
	}
	res := make([]*banexg.Ticker, 0, len(markets))
	for _, m := range markets { // keep the request order
		if t := byID[m.ID]; t != nil {
			t.Symbol = m.Symbol
			res = append(res, t)
		}
	}
	return res, nil
}

func (e *Tiger) parseBrief(b *Brief, _ []*banexg.Market) *banexg.Ticker {
	t := &banexg.Ticker{
		Symbol: b.Symbol, TimeStamp: int64(b.LatestTime),
		Bid: float64(b.BidPrice), BidVolume: float64(b.BidSize), Ask: float64(b.AskPrice), AskVolume: float64(b.AskSize),
		Open: float64(b.Open), High: float64(b.High), Low: float64(b.Low), Close: float64(b.LatestPrice),
		Last: float64(b.LatestPrice), BaseVolume: float64(b.Volume), QuoteVolume: float64(b.Amount),
		PreviousClose: float64(b.PreClose),
	}
	if b.Status == "HALTED" || b.Status == "SUSPENDED" { // other values (NORMAL) mean trading as usual
		t.Status = banexg.StatusSuspended
	}
	if t.TimeStamp <= 0 {
		t.TimeStamp = e.MilliSeconds()
	}
	if t.PreviousClose > 0 {
		t.Change = t.Last - t.PreviousClose
		t.Percentage = t.Change / t.PreviousClose * 100
	}
	return t
}

// FetchOrderBook returns quote_depth (needs the Level 2 / depth permission of the market). limit>0 keeps that many
// levels per side. params[banexg.ParamSession] selects the pre, regular, post or night session.
func (e *Tiger) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if args, err = e.quoteParams(args); err != nil {
		return nil, err
	}
	args["symbols"], args["market"] = []string{market.ID}, marketOf(market)
	if err = setTradeSession(args); err != nil {
		return nil, err
	}
	rows, err := requestTo[[]Depth](e, "FetchOrderBook", MethodDepth, args)
	if err != nil {
		return nil, err
	}
	if len(*rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no depth for %s", symbol)
	}
	d := (*rows)[0]
	side := func(isBuy bool, rows []DepthLevel) *banexg.OdBookSide {
		levels := make([][2]float64, 0, len(rows))
		for _, r := range rows {
			if r.Price > 0 {
				levels = append(levels, [2]float64{float64(r.Price), float64(r.Volume)})
			}
		}
		sort.Slice(levels, func(i, j int) bool {
			if isBuy {
				return levels[i][0] > levels[j][0]
			}
			return levels[i][0] < levels[j][0]
		})
		if limit > 0 && len(levels) > limit {
			levels = levels[:limit]
		}
		return banexg.NewOdBookSide(isBuy, max(limit, len(levels)), levels)
	}
	return &banexg.OrderBook{
		Symbol: market.Symbol, TimeStamp: e.MilliSeconds(), Asks: side(false, d.Asks), Bids: side(true, d.Bids),
		Limit: max(limit, len(d.Asks), len(d.Bids)),
	}, nil
}

// FetchOHLCV returns bars ascending. Tiger bars are forward-adjusted ("br") by default; this adapter asks for raw
// ("nr") bars unless params[banexg.ParamAdjust] is AdjPre; AdjPost is not available. Without since the latest
// `limit` bars (default 251) are returned (up to 1200 in one request, params["until"] ms bounds the end); with
// since the pages are followed with page_token. Daily bars are stamped 00:00 of the exchange date.
// History requests consume the account's kline quota (see get_kline_quota).
func (e *Tiger) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	period, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	right := "nr"
	if adjust, set := args[banexg.ParamAdjust]; set {
		delete(args, banexg.ParamAdjust)
		switch adjust {
		case banexg.AdjNone:
		case banexg.AdjPre:
			right = "br"
		case banexg.AdjPost:
			return nil, errs.NewMsg(errs.CodeNotSupport, "tiger does not provide backward-adjusted bars")
		default:
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid adjust %q", adjust)
		}
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if limit <= 0 {
		limit = defKlineLimit
	}
	if args, err = e.quoteParams(args); err != nil {
		return nil, err
	}
	if err = setTradeSession(args); err != nil {
		return nil, err
	}
	args["symbols"], args["period"], args["right"] = []string{market.ID}, period, right
	args["begin_time"], args["end_time"] = int64(-1), int64(-1)
	if since > 0 {
		args["begin_time"] = since
	}
	if until > 0 {
		args["end_time"] = until
	}
	args["limit"] = min(limit, klineMaxLimit) // page_token needs every other parameter unchanged
	var res []*banexg.Kline
	for {
		rows, err := requestTo[[]KlineResp](e, "FetchOHLCV", MethodKline, args)
		if err != nil {
			return nil, err
		}
		next := ""
		for _, r := range *rows {
			next = r.NextPageToken
			for _, b := range r.Items {
				res = append(res, &banexg.Kline{Time: int64(b.Time), Open: float64(b.Open), High: float64(b.High),
					Low: float64(b.Low), Close: float64(b.Close), Volume: float64(b.Volume), Quote: float64(b.Amount)})
			}
		}
		if since <= 0 || next == "" || len(res) >= limit { // newest bars come in one request
			break
		}
		args["page_token"] = next
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
	if since > 0 {
		res = slices.DeleteFunc(res, func(k *banexg.Kline) bool { return k.Time < since })
		if len(res) > limit {
			res = res[:limit]
		}
	} else if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

// setTradeSession translates banexg.ParamSession into trade_session of market data requests.
func setTradeSession(args map[string]interface{}) *errs.Error {
	s := utils.PopMapVal(args, banexg.ParamSession, "")
	if s == "" {
		return nil
	}
	native := map[string]string{banexg.SessionPre: "PreMarket", banexg.SessionRegular: "Regular",
		banexg.SessionPost: "AfterHours", banexg.SessionNight: "OverNight"}[s]
	if native == "" {
		return errs.NewMsg(errs.CodeNotSupport, "tiger market data supports session pre, regular, post and night, not %q", s)
	}
	args["trade_session"] = native
	return nil
}
