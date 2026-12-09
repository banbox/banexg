package saxo

import (
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	priceChunk    = 100  // Uics per infoprices/list request
	chartMaxCount = 1200 // samples per chart/v3 request
	defChartLimit = 500
)

// fetchPrices reads infoprices of the markets (one AssetType per request, chunked).
func (e *Saxo) fetchPrices(caller string, ms []*banexg.Market, fieldGroups string, params map[string]interface{}) ([]*Price, []*banexg.Info, *errs.Error) {
	byType := map[string][]string{}
	var order []string
	for _, m := range ms {
		uic, at := uicOf(m)
		if _, ok := byType[at]; !ok {
			order = append(order, at)
		}
		byType[at] = append(byType[at], strconv.FormatInt(uic, 10))
	}
	var prices []*Price
	var infos []*banexg.Info
	for _, at := range order {
		uics := byType[at]
		for i := 0; i < len(uics); i += priceChunk {
			args := utils.SafeParams(params)
			args["AssetType"], args["FieldGroups"] = at, fieldGroups
			args["Uics"] = join(uics[i:min(i+priceChunk, len(uics))])
			raw, err := e.call(caller, MethodInfoPriceList, args)
			if err != nil {
				return nil, nil, err
			}
			var rsp pagesOf
			if err = utils.UnmarshalTo(raw, &rsp); err != nil {
				return nil, nil, err
			}
			items, rows, err := utils.DecodeRows[Price](rsp.Data)
			if err != nil {
				return nil, nil, err
			}
			prices = append(prices, items...)
			infos = append(infos, rows...)
		}
	}
	return prices, infos, nil
}

func join(parts []string) string {
	s := ""
	for i, p := range parts {
		if i > 0 {
			s += ","
		}
		s += p
	}
	return s
}

// usableMarkets returns the markets of the symbols, or every loaded market when none is given.
func (e *Saxo) usableMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	if len(symbols) > 0 {
		return e.SymbolMarkets(symbols)
	}
	mar, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Market, 0, len(mar))
	for _, m := range mar {
		res = append(res, m)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Symbol < res[j].Symbol })
	return res, nil
}

// noAccess tells prices of instruments the user has no market data subscription for (zero quote, PriceType "NoAccess").
func (p *Price) noAccess() bool {
	return p.Quote.PriceTypeBid == "NoAccess" && p.Quote.PriceTypeAsk == "NoAccess"
}

func (e *Saxo) parseTicker(p *Price, info *banexg.Info) *banexg.Ticker {
	q := &p.Quote
	t := &banexg.Ticker{
		Symbol: e.symbolOf(p.Uic, p.AssetType), TimeStamp: utils.ParseTimeMs(p.LastUpdated),
		Bid: float64(q.Bid), Ask: float64(q.Ask), BidVolume: float64(p.PriceInfoDetails.BidSize), AskVolume: float64(p.PriceInfoDetails.AskSize),
		High: float64(p.PriceInfo.High), Low: float64(p.PriceInfo.Low), Open: float64(p.PriceInfoDetails.Open),
		Last: float64(p.PriceInfoDetails.LastTraded), PreviousClose: float64(p.PriceInfoDetails.LastClose),
		BaseVolume: float64(p.PriceInfoDetails.Volume), Info: info,
	}
	if t.Last == 0 { // forex has no trades: the mid price is the last price
		t.Last = float64(q.Mid)
		if t.Last == 0 && t.Bid > 0 && t.Ask > 0 {
			t.Last = (t.Bid + t.Ask) / 2
		}
	}
	t.Close = t.Last
	if t.PreviousClose > 0 && t.Last > 0 { // the feed's NetChange/PercentChange may be based on a delayed or other price
		t.Change = t.Last - t.PreviousClose
		t.Percentage = t.Change / t.PreviousClose * 100
	}
	return t
}

func (e *Saxo) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeForbidden, "no price for %s: the account has no market data access (PriceType NoAccess)", symbol)
	}
	return tickers[0], nil
}

// FetchTickers returns prices of the symbols (every loaded market when none is given: use it with care,
// it needs one request per 100 instruments). Prices may be delayed: Info.Quote.DelayedByMinutes tells.
func (e *Saxo) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	ms, err := e.usableMarkets(symbols)
	if err != nil {
		return nil, err
	}
	prices, infos, err := e.fetchPrices("FetchTickers", ms, "Quote,PriceInfo,PriceInfoDetails", params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(prices))
	for i, p := range prices {
		if !p.noAccess() {
			res = append(res, e.parseTicker(p, infos[i]))
		}
	}
	return res, nil
}

// pick returns the price component of a sample: forex samples carry bid/ask sets (mid is their average),
// other instruments plain last traded values.
func (s *ChartSample) pick(forex bool, price string) (o, h, l, c float64) {
	if !forex {
		return float64(s.Open), float64(s.High), float64(s.Low), float64(s.Close)
	}
	switch price {
	case "bid":
		return float64(s.OpenBid), float64(s.HighBid), float64(s.LowBid), float64(s.CloseBid)
	case "ask":
		return float64(s.OpenAsk), float64(s.HighAsk), float64(s.LowAsk), float64(s.CloseAsk)
	}
	return float64(s.OpenAsk+s.OpenBid) / 2, float64(s.HighAsk+s.HighBid) / 2,
		float64(s.LowAsk+s.LowBid) / 2, float64(s.CloseAsk+s.CloseBid) / 2
}

// FetchOHLCV reads chart/v3 samples (ascending). since<=0 returns the latest limit samples (up to params
// until, default now), otherwise samples from since on. limit<=0 means 500; more than 1200 are paged.
// Forex price component: params[banexg.ParamPriceType] mid (default) | bid | ask. params[session]="ext"/"all" adds
// pre/post market samples of stocks. Volume is 0 for forex.
func (e *Saxo) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	native, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	horizon, _ := strconv.Atoi(native)
	if limit <= 0 {
		limit = defChartLimit
	}
	uic, at := uicOf(market)
	price := utils.PopMapVal(args, banexg.ParamPriceType, "mid")
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	extended, err := extendedHours(utils.PopMapVal(args, banexg.ParamSession, banexg.OrdSessionRegular))
	if err != nil {
		return nil, err
	}
	forex := at == atFxSpot
	tfMS := int64(horizon) * 60_000
	var res []*banexg.Kline
	seen := map[int64]bool{}
	latest := since <= 0
	cursor := since
	if latest {
		cursor = until
		if cursor <= 0 {
			cursor = e.MilliSeconds() + tfMS
		}
	}
	for len(res) < limit {
		count := min(limit-len(res), chartMaxCount)
		q := map[string]interface{}{banexg.ParamAccount: e.GetAccName(args), "Uic": uic, "AssetType": at, "Horizon": horizon,
			"Count": count, "Time": time.UnixMilli(cursor).UTC().Format("2006-01-02T15:04:05Z")}
		if latest {
			q["Mode"] = "UpTo"
		} else {
			q["Mode"] = "From"
		}
		if extended {
			q["ExtendedHoursEnabled"] = true
		}
		raw, err := e.call("FetchOHLCV", MethodChart, q)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Data []json.RawMessage `json:"Data"`
		}
		if err = utils.UnmarshalTo(raw, &rsp); err != nil {
			return nil, err
		}
		samples, _, err := utils.DecodeRows[ChartSample](rsp.Data)
		if err != nil {
			return nil, err
		}
		var page []*banexg.Kline
		for _, s := range samples {
			ts := utils.ParseTimeMs(s.Time)
			if ts == 0 || seen[ts] || until > 0 && ts > until {
				continue
			}
			seen[ts] = true
			o, h, l, c := s.pick(forex, price)
			page = append(page, &banexg.Kline{Time: ts, Open: o, High: h, Low: l, Close: c, Volume: float64(s.Volume)})
		}
		if len(page) == 0 {
			break
		}
		sort.Slice(page, func(i, j int) bool { return page[i].Time < page[j].Time })
		if latest {
			res = append(page, res...)
			cursor = page[0].Time - 1000
			if len(samples) < count {
				break
			}
		} else {
			res = append(res, page...)
			cursor = page[len(page)-1].Time + tfMS
			if len(samples) < count || cursor > e.MilliSeconds() {
				break
			}
		}
	}
	if len(res) > limit {
		if latest {
			res = res[len(res)-limit:]
		} else {
			res = res[:limit]
		}
	}
	return res, nil
}

// bookOf builds an order book from the MarketDepth arrays, or from the best bid/ask when there is no depth.
func (e *Saxo) bookOf(p *Price, limit int) *banexg.OrderBook {
	var asks, bids [][2]float64
	if d := p.MarketDepth; d != nil {
		for i := range d.Ask {
			if i < len(d.AskSize) {
				asks = append(asks, [2]float64{float64(d.Ask[i]), float64(d.AskSize[i])})
			}
		}
		for i := range d.Bid {
			if i < len(d.BidSize) {
				bids = append(bids, [2]float64{float64(d.Bid[i]), float64(d.BidSize[i])})
			}
		}
	}
	sym, ts := e.symbolOf(p.Uic, p.AssetType), utils.ParseTimeMs(p.LastUpdated)
	if len(asks) == 0 && len(bids) == 0 { // no depth data: the best bid/ask, of unknown size when the quote has none
		return banexg.NewQuoteBook(sym, float64(p.Quote.Bid), float64(p.PriceInfoDetails.BidSize),
			float64(p.Quote.Ask), float64(p.PriceInfoDetails.AskSize), ts)
	}
	depth := limit
	if depth <= 0 {
		depth = max(len(asks), len(bids), 1)
	}
	return &banexg.OrderBook{Symbol: sym, TimeStamp: ts, Nonce: ts, Limit: limit,
		Asks: banexg.NewOdBookSide(false, depth, asks), Bids: banexg.NewOdBookSide(true, depth, bids)}
}

// FetchOrderBook returns the quote with market depth when the account has it (stocks), else the best
// bid/ask only. limit<=0 returns every level.
func (e *Saxo) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	prices, _, err := e.fetchPrices("FetchOrderBook", []*banexg.Market{market}, "Quote,PriceInfoDetails,MarketDepth", args)
	if err != nil {
		return nil, err
	}
	if len(prices) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty infoprices result for %s", symbol)
	}
	if prices[0].noAccess() {
		return nil, errs.NewMsg(errs.CodeForbidden, "no order book for %s: the account has no market data access (PriceType NoAccess)", symbol)
	}
	return e.bookOf(prices[0], limit), nil
}
