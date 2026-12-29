package coinbase

import (
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchTicker combines the product (24h stats) with the latest best bid/ask of the public ticker endpoint.
func (e *Coinbase) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["product_id"] = market.ID
	p, info, err := banexg.RequestItem[Product](e.Exchange, "FetchTicker", MethodGetProduct, utils.SafeParams(args))
	if err != nil {
		return nil, err
	}
	args["limit"] = 1
	tk, _, err := banexg.RequestItem[TickerRes](e.Exchange, "FetchTicker", MethodGetTicker, args)
	if err != nil {
		return nil, err
	}
	if tk.BestBid > 0 {
		p.BestBid, p.BestAsk = tk.BestBid, tk.BestAsk
	}
	return parseTicker(e, p, info), nil
}

// FetchTickers returns the tickers of the given symbols (all when empty). The product list carries no
// best bid/ask, so Bid and Ask stay 0 here; use FetchTicker for them.
func (e *Coinbase) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	if _, _, err := e.LoadArgsMarketType(args, symbols...); err != nil {
		return nil, err
	}
	raw, err := e.RequestData("FetchTickers", MethodGetProducts, nil)
	if err != nil {
		return nil, err
	}
	var res Products
	if err := utils.UnmarshalTo(raw, &res); err != nil {
		return nil, err
	}
	tickers := make([]*banexg.Ticker, 0, len(res.Products))
	for _, p := range res.Products {
		tickers = append(tickers, parseTicker(e, p, nil))
	}
	return banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols)), nil
}

func parseTicker(e *Coinbase, p *Product, info *banexg.Info) *banexg.Ticker {
	symbol := p.ProductId
	if m := e.MarketByID(p.ProductId, banexg.MarketSpot); m != nil {
		symbol = m.Symbol
	}
	last, pct := float64(p.Price), float64(p.PricePct24h)
	open := last / (1 + pct/100)
	return &banexg.Ticker{
		Symbol:        symbol,
		TimeStamp:     e.MilliSeconds(),
		Bid:           float64(p.BestBid),
		Ask:           float64(p.BestAsk),
		High:          float64(p.High24h),
		Low:           float64(p.Low24h),
		Open:          open,
		PreviousClose: open, // 24h rolling: price_percentage_change_24h is relative to the price 24h ago
		Close:         last,
		Last:          last,
		Change:        last - open,
		Percentage:    pct,
		BaseVolume:    float64(p.Volume24h),
		QuoteVolume:   float64(p.Volume24h) * last,
		Info:          info,
	}
}

// FetchOHLCV reads public candles (at most 350 per request, newest first on the wire). Without since the
// newest `limit` candles ending at params["until"] (default now) are returned; with since the earliest
// `limit` from there (all up to until when limit <= 0).
func (e *Coinbase) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = banexg.PopPriceType(e.Name, args); err != nil {
		return nil, err
	}
	gran, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	step, _ := utils.TFToSecSafe(timeframe)
	stepS := int64(step)
	now := e.MilliSeconds() / 1000
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)) / 1000
	if until <= 0 || until > now {
		until = now
	}
	from := since / 1000
	if since <= 0 {
		n := limit
		if n <= 0 {
			n = maxCandles
		}
		from = until - int64(n)*stepS
	}
	args["product_id"], args["granularity"] = market.ID, gran
	var res []*banexg.Kline
	for from < until {
		to := min(from+maxCandles*stepS, until)
		args["start"], args["end"] = from, to
		raw, err := e.RequestData("FetchOHLCV", MethodGetCandles, utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		var page struct {
			Candles []Candle `json:"candles"`
		}
		if err = utils.UnmarshalTo(raw, &page); err != nil {
			return nil, err
		}
		for _, c := range page.Candles {
			res = append(res, candleToKline(&c))
		}
		from = to
		if since > 0 && limit > 0 && len(res) >= limit {
			break
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

func candleToKline(c *Candle) *banexg.Kline {
	return &banexg.Kline{Time: int64(c.Start) * 1000, Open: float64(c.Open), High: float64(c.High),
		Low: float64(c.Low), Close: float64(c.Close), Volume: float64(c.Volume)}
}

func (e *Coinbase) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["product_id"] = market.ID
	if limit > 0 {
		args["limit"] = limit
	}
	res, _, err := banexg.RequestItem[BookRes](e.Exchange, "FetchOrderBook", MethodGetBook, args)
	if err != nil {
		return nil, err
	}
	b := res.PriceBook
	ts, local := utils.ParseTimeMs(b.Time), false
	if ts == 0 {
		ts, local = e.MilliSeconds(), true
	}
	book := toBook(market, ts, levelPairs(b.Asks), levelPairs(b.Bids), limit)
	book.LocalStamp = local
	return book, nil
}

func levelPairs(levels []BookLevel) [][2]float64 {
	res := make([][2]float64, len(levels))
	for i, l := range levels {
		res[i] = [2]float64{float64(l.Price), float64(l.Size)}
	}
	return res
}

func toBook(market *banexg.Market, ts int64, asks, bids [][2]float64, limit int) *banexg.OrderBook {
	return banexg.NewOrderBook(market.Symbol, ts, 0, asks, bids, limit, limit)
}
