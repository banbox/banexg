package kucoin

import (
	"slices"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	maxSpotCandles = 1500
	maxFutCandles  = 500
	defCandles     = 100
)

func (e *KuCoin) listSpotTickers() ([]*banexg.Ticker, *errs.Error) {
	data, _, err := banexg.RequestItem[SpotTickers](e.Exchange, "FetchTickers", MethodSpotGetTickers, nil)
	if err != nil {
		return nil, err
	}
	ts := int64(data.Time)
	res := make([]*banexg.Ticker, 0, len(data.Ticker))
	for i := range data.Ticker {
		res = append(res, parseSpotTicker(e, &data.Ticker[i], ts))
	}
	return res, nil
}

func parseSpotTicker(e *KuCoin, t *SpotTicker, ts int64) *banexg.Ticker {
	last := float64(t.Last)
	tk := &banexg.Ticker{
		Symbol:      e.SymbolByID(t.Symbol, banexg.MarketSpot),
		TimeStamp:   ts,
		Bid:         float64(t.Buy),
		BidVolume:   float64(t.BestBidSize),
		Ask:         float64(t.Sell),
		AskVolume:   float64(t.BestAskSize),
		High:        float64(t.High),
		Low:         float64(t.Low),
		Open:        last - float64(t.ChangePrice),
		Close:       last,
		Last:        last,
		Average:     float64(t.AveragePrice),
		BaseVolume:  float64(t.Vol),
		QuoteVolume: float64(t.VolValue),
	}
	return setChangeFromOpen(tk, float64(t.ChangePrice))
}

// setChangeFromOpen sets Change and, from the 24h-ago price (last - change, the rolling ticker base),
// PreviousClose and Percentage; the exchange's rate is rounded to 4 decimals, so it is not used.
func setChangeFromOpen(t *banexg.Ticker, change float64) *banexg.Ticker {
	t.Change, t.PreviousClose = change, t.Last-change
	if t.PreviousClose > 0 {
		t.Percentage = change / t.PreviousClose * 100
	}
	return t
}

// listFutTickers merges the 24h statistics of the contract list with the best bid/ask of allTickers.
func (e *KuCoin) listFutTickers() ([]*banexg.Ticker, *errs.Error) {
	contracts, infos, err := banexg.RequestList[Contract](e.Exchange, "FetchTickers", MethodFutGetContracts, nil)
	if err != nil {
		return nil, err
	}
	quotes, _, err := banexg.RequestList[FutTicker](e.Exchange, "FetchTickers", MethodFutGetTickers, nil)
	if err != nil {
		return nil, err
	}
	bySymbol := make(map[string]*FutTicker, len(quotes))
	for _, q := range quotes {
		bySymbol[q.Symbol] = q
	}
	res := make([]*banexg.Ticker, 0, len(contracts))
	now := e.MilliSeconds()
	for i, c := range contracts {
		if c.Type != contractPerp {
			continue
		}
		t := parseFutTicker(c, bySymbol[c.Symbol], e.MarketByID(c.Symbol, contractType(c)), now)
		t.Info = infos[i]
		res = append(res, t)
	}
	return res, nil
}

// parseFutTicker maps the 24h statistics of a contract. Linear volumeOf24h is already in base units (checked
// against turnover/price) and turnoverOf24h in quote currency; for inverse contracts volumeOf24h counts USD lots
// and turnoverOf24h the base coin.
func parseFutTicker(c *Contract, q *FutTicker, market *banexg.Market, now int64) *banexg.Ticker {
	mul := banexg.SizeMul(market)
	last := float64(c.LastTradePrice)
	t := &banexg.Ticker{
		Symbol:     c.Symbol,
		TimeStamp:  now,
		High:       float64(c.HighPrice),
		Low:        float64(c.LowPrice),
		Open:       last - float64(c.PriceChg),
		Close:      last,
		Last:       last,
		MarkPrice:  float64(c.MarkPrice),
		IndexPrice: float64(c.IndexPrice),
	}
	if market != nil {
		t.Symbol = market.Symbol
	}
	if c.IsInverse {
		t.BaseVolume, t.QuoteVolume = float64(c.TurnoverOf24h), float64(c.VolumeOf24h)
	} else {
		t.BaseVolume, t.QuoteVolume = float64(c.VolumeOf24h), float64(c.TurnoverOf24h)
	}
	if q != nil {
		t.Bid, t.BidVolume = float64(q.BestBidPrice), float64(q.BestBidSize)*mul
		t.Ask, t.AskVolume = float64(q.BestAskPrice), float64(q.BestAskSize)*mul
		// the venue's time of the quote; `now` is only the fallback for a contract without one
		if ms := int64(q.Ts) / 1e6; ms > 0 {
			t.TimeStamp = ms
		}
	}
	return setChangeFromOpen(t, float64(c.PriceChg))
}

func (e *KuCoin) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args[banexg.ParamMarket] = market.Type // LoadArgsMarket consumed it; FetchTickers resolves the type again
	tickers, err := e.FetchTickers([]string{market.Symbol}, args)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
	}
	return tickers[0], nil
}

func (e *KuCoin) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Ticker
	if slices.Contains(types, banexg.MarketSpot) {
		items, err := e.listSpotTickers()
		if err != nil {
			return nil, err
		}
		res = append(res, items...)
	}
	if slices.Contains(types, banexg.MarketLinear) || slices.Contains(types, banexg.MarketInverse) {
		items, err := e.listFutTickers()
		if err != nil {
			return nil, err
		}
		for _, t := range items {
			if m, err := e.GetMarket(t.Symbol); err == nil && slices.Contains(types, m.Type) {
				res = append(res, t)
			}
		}
	}
	return banexg.FilterTickers(res, banexg.BuildSymbolSet(symbols)), nil
}

// candleWindow resolves the [from, to) range in the unit of tfUnit (secs per candle) for a candle request:
// since/until bound the window, otherwise it ends now; n candles are requested (default 100 without since).
func candleWindow(since, until, nowMs int64, limit, maxN int, tfMs int64) (from, to int64, n int) {
	n = limit
	if n <= 0 {
		n = maxN
		if since <= 0 {
			n = defCandles
		}
	}
	n = min(n, maxN)
	span := int64(n) * tfMs
	switch {
	case since > 0:
		from, to = since, since+span
		if until > 0 && until < to {
			to = until
		}
	case until > 0:
		from, to = until-span, until
	default:
		from, to = nowMs-span, nowMs
	}
	return from, to, n
}

// FetchOHLCV reads klines. Spot candles are limited to 1500 per call and futures to 500; volumes of
// linear contracts are converted from lots to base units.
func (e *KuCoin) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = banexg.PopPriceType(e.Name, args); err != nil {
		return nil, err
	}
	secs, err_ := utils.TFToSecSafe(timeframe)
	if err_ != nil {
		return nil, errs.New(errs.CodeInvalidTimeFrame, err_)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	tfMs := int64(secs) * 1000
	args["symbol"] = market.ID
	var klines []*banexg.Kline
	if market.Spot {
		tf, err := e.TimeFrame(timeframe)
		if err != nil {
			return nil, err
		}
		from, to, _ := candleWindow(since, until, e.MilliSeconds(), limit, maxSpotCandles, tfMs)
		args["type"], args["startAt"], args["endAt"] = tf, from/1000, to/1000
		raw, err := e.RequestData("FetchOHLCV", MethodSpotGetCandles, args)
		if err != nil {
			return nil, err
		}
		if klines, err = parseSpotKlines(raw); err != nil {
			return nil, err
		}
	} else {
		gran, ok := futTFMap[timeframe]
		if !ok {
			return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kucoin futures does not support timeframe %s", timeframe)
		}
		from, to, _ := candleWindow(since, until, e.MilliSeconds(), limit, maxFutCandles, tfMs)
		args["granularity"], args["from"], args["to"] = gran, from, to
		raw, err := e.RequestData("FetchOHLCV", MethodFutGetCandles, args)
		if err != nil {
			return nil, err
		}
		if klines, err = parseFutKlines(raw, market); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(klines, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	klines = slices.DeleteFunc(klines, func(k *banexg.Kline) bool { return since > 0 && k.Time < since || until > 0 && k.Time >= until })
	if limit > 0 && len(klines) > limit {
		if since > 0 {
			klines = klines[:limit]
		} else {
			klines = klines[len(klines)-limit:]
		}
	}
	return klines, nil
}

// parseSpotKlines reads rows [time(s), open, close, high, low, volume(base), turnover(quote)].
func parseSpotKlines(raw []byte) ([]*banexg.Kline, *errs.Error) {
	var rows [][]string
	if err := utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		res = append(res, &banexg.Kline{Time: int64(utils.StrToFloat(r[0])) * 1000, Open: utils.StrToFloat(r[1]), Close: utils.StrToFloat(r[2]),
			High: utils.StrToFloat(r[3]), Low: utils.StrToFloat(r[4]), Volume: utils.StrToFloat(r[5]), Quote: utils.StrToFloat(r[6])})
	}
	return res, nil
}

// setFutVolume sets a contract bar's volumes from its lots and turnover. Inverse lots are worth 1 USD and no coin
// volume is served (turnover repeats the lots), so it is estimated.
func setFutVolume(k *banexg.Kline, market *banexg.Market, lots, turnover float64) {
	if market.Inverse {
		k.Quote = banexg.FillCost(market, lots, 0)
		k.Volume = banexg.EstBaseVolume(k.Quote, k.High, k.Low, k.Close)
		return
	}
	k.Volume, k.Quote = lots*banexg.SizeMul(market), turnover
}

// parseFutKlines reads rows [time(ms), open, high, low, close, volume(lots), turnover].
func parseFutKlines(raw []byte, market *banexg.Market) ([]*banexg.Kline, *errs.Error) {
	var rows [][]utils.Num
	if err := utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		k := &banexg.Kline{Time: int64(r[0]), Open: float64(r[1]), High: float64(r[2]), Low: float64(r[3]),
			Close: float64(r[4])}
		turnover := 0.0
		if len(r) > 6 {
			turnover = float64(r[6])
		}
		setFutVolume(k, market, float64(r[5]), turnover)
		res = append(res, k)
	}
	return res, nil
}

// FetchOrderBook returns the public snapshot with 20 or 100 levels (larger depths need the signed full book).
func (e *KuCoin) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	size, method := 20, MethodSpotGetBook
	if limit > 20 {
		size = 100
	}
	args["size"] = size
	args["symbol"] = market.ID
	if !market.Spot {
		method = MethodFutGetBook
	}
	book, _, err := banexg.RequestItem[Book](e.Exchange, "FetchOrderBook", method, args)
	if err != nil {
		return nil, err
	}
	res := parseBook(market, book, limit)
	res.Trim(limit) // the venue serves fixed depth sizes only
	return res, nil
}

func bookSide(market *banexg.Market, levels [][]utils.Num) [][2]float64 {
	mul := banexg.SizeMul(market)
	res := make([][2]float64, 0, len(levels))
	for _, l := range levels {
		if len(l) >= 2 {
			res = append(res, [2]float64{float64(l[0]), float64(l[1]) * mul})
		}
	}
	return res
}

func parseBook(market *banexg.Market, b *Book, limit int) *banexg.OrderBook {
	ts := int64(b.Time)
	if ts == 0 {
		ts = int64(b.Timestamp)
	}
	if ts == 0 {
		ts = nsToMs(b.Ts)
	}
	asks, bids := bookSide(market, b.Asks), bookSide(market, b.Bids)
	return banexg.NewOrderBook(market.Symbol, ts, int64(b.Sequence), asks, bids, 0, limit)
}

// listFundingRates reads the funding state of all perpetual contracts from the contract list.
func (e *KuCoin) listFundingRates() ([]*banexg.FundingRateCur, *errs.Error) {
	items, infos, err := banexg.RequestList[Contract](e.Exchange, "FetchFundingRates", MethodFutGetContracts, nil)
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	var res []*banexg.FundingRateCur
	for i, c := range items {
		if c.Type != contractPerp {
			continue
		}
		res = append(res, &banexg.FundingRateCur{
			Symbol:           e.SymbolByID(c.Symbol, contractType(c)),
			FundingRate:      float64(c.FundingFeeRate),
			NextFundingRate:  float64(c.PredictedFundingFeeRate),
			Timestamp:        now,
			MarkPrice:        float64(c.MarkPrice),
			IndexPrice:       float64(c.IndexPrice),
			FundingTimestamp: now + int64(c.NextFundingRateTime), // the contract list gives the time left in ms
			Interval:         strconv.Itoa(int(time.Duration(c.FundingRateGranularity)*time.Millisecond/time.Hour)) + "h",
			Info:             infos[i],
		})
	}
	return res, nil
}

func (e *KuCoin) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	marketType, _, err := e.LoadArgsMarketType(utils.SafeParams(params), symbols...)
	if err != nil {
		return nil, err
	}
	all, err := e.listFundingRates()
	if err != nil {
		return nil, err
	}
	if marketType != banexg.MarketLinear && marketType != banexg.MarketInverse {
		marketType = ""
	}
	all = banexg.FilterByMarketType(e.Exchange, all, marketType, func(r *banexg.FundingRateCur) string { return r.Symbol })
	set := banexg.BuildSymbolSet(symbols)
	if set == nil {
		return all, nil
	}
	var res []*banexg.FundingRateCur
	for _, r := range all {
		if _, ok := set[r.Symbol]; ok {
			res = append(res, r)
		}
	}
	return res, nil
}

func (e *KuCoin) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	rates, err := e.FetchFundingRates([]string{market.Symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(rates) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "funding rate not found: %s", symbol)
	}
	return rates[0], nil
}

// FetchFundingRateHistory returns settled rates ascending; without since the last 7 days are read.
func (e *KuCoin) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for kucoin FetchFundingRateHistory")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["symbol"] = market.ID
	return banexg.FundingBackward(since, until, limit, 100, func(to int64) ([]*banexg.FundingRate, *errs.Error) {
		if to <= 0 {
			to = e.MilliSeconds()
		}
		req := utils.SafeParams(args)
		req["from"], req["to"] = since, to
		if since <= 0 {
			req["from"] = to - 30*24*3600*1000
		}
		items, infos, err := banexg.RequestList[FundingHist](e.Exchange, "FetchFundingRateHistory", MethodFutGetFundHist, req)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(items))
		for i, it := range items {
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.FundingRate), Timestamp: int64(it.Timepoint), Info: infos[i]})
		}
		return res, nil
	})
}
