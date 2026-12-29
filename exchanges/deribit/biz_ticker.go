package deribit

import (
	"slices"
	"sort"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// perSymbolTickers: up to this many requested symbols are fetched one by one through public/ticker (which
// also carries greeks, sizes and funding); more are served by the by-currency book summaries.
const perSymbolTickers = 8

func firstNum(vals ...utils.Num) float64 {
	for _, v := range vals {
		if v != 0 {
			return float64(v)
		}
	}
	return 0
}

// parseTicker converts a public/ticker result, a book summary row or a ticker.* push. Option prices are
// quoted in the underlying coin for coin-margined options; greeks and IV are served by FetchGreeks.
func (e *Deribit) parseTicker(t *TickerRsp, info *banexg.Info) *banexg.Ticker {
	last := firstNum(t.LastPrice, t.Last)
	pct := firstNum(t.Stats.PriceChange, t.PriceChange)
	open := last
	if pct > -100 {
		open = last / (1 + pct/100)
	}
	ts := firstNum(t.Timestamp, t.Creation)
	quoteVol := firstNum(t.Stats.VolumeNotional, t.VolumeNotional, t.Stats.VolumeUsd, t.VolumeUsd)
	if m := e.MarketByID(t.InstrumentName, ""); m != nil && m.Option && m.Inverse {
		quoteVol = 0 // coin-settled premiums are priced in coin, the ticker only states the turnover in USD
	}
	return &banexg.Ticker{
		Symbol:        e.SymbolByID(t.InstrumentName, ""),
		TimeStamp:     int64(ts),
		Bid:           firstNum(t.BestBid, t.BidPrice),
		BidVolume:     float64(t.BestBidAmount),
		Ask:           firstNum(t.BestAsk, t.AskPrice),
		AskVolume:     float64(t.BestAskAmount),
		High:          firstNum(t.Stats.High, t.High),
		Low:           firstNum(t.Stats.Low, t.Low),
		Open:          open,
		PreviousClose: open, // price_change is the rolling 24h change: the base is the price 24h ago
		Close:         last,
		Last:          last,
		Change:        last - open,
		Percentage:    pct,
		BaseVolume:    firstNum(t.Stats.Volume, t.Volume),
		QuoteVolume:   quoteVol,
		MarkPrice:     float64(t.MarkPrice),
		IndexPrice:    float64(t.IndexPrice),
		OpenInterest:  float64(t.OpenInterest),
		Settle:        float64(t.Settlement),
		UpperLimit:    float64(t.MaxPrice),
		LowerLimit:    float64(t.MinPrice),
		Info:          info,
	}
}

// FetchGreeks returns greeks and IV of the given option symbols (one public/ticker request each; symbols are required).
func (e *Deribit) FetchGreeks(symbols []string, params map[string]interface{}) ([]*banexg.OptionGreeks, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols is required")
	}
	res := make([]*banexg.OptionGreeks, 0, len(symbols))
	for _, symbol := range symbols {
		args, market, err := e.LoadArgsMarket(symbol, params)
		if err != nil {
			return nil, err
		}
		if !market.Option {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s is not an option", symbol)
		}
		args["instrument_name"] = market.ID
		t, info, err := utils.ItemOf[TickerRsp](e.RequestData("FetchGreeks", MethodGetTicker, args))
		if err != nil {
			return nil, err
		}
		g := &banexg.OptionGreeks{
			Symbol: symbol, TimeStamp: int64(t.Timestamp), MarkPrice: float64(t.MarkPrice), Underlying: float64(t.Underlying),
			MarkIV: float64(t.MarkIV) / 100, BidIV: float64(t.BidIV) / 100, AskIV: float64(t.AskIV) / 100, Info: info,
		}
		if t.Greeks != nil {
			g.Delta, g.Gamma, g.Vega, g.Theta, g.Rho = t.Greeks.Delta, t.Greeks.Gamma, t.Greeks.Vega, t.Greeks.Theta, t.Greeks.Rho
		}
		res = append(res, g)
	}
	return res, nil
}

func (e *Deribit) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["instrument_name"] = market.ID
	t, info, err := utils.ItemOf[TickerRsp](e.RequestData("FetchTicker", MethodGetTicker, args))
	if err != nil {
		return nil, err
	}
	return e.parseTicker(t, info), nil
}

// FetchTickers returns tickers of the symbols, or of every active market of the market type (params market).
func (e *Deribit) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	explicit := utils.GetMapVal(args, banexg.ParamMarket, "") // LoadArgsMarketType pops it; per-symbol lookups need it
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamContract)
	if len(symbols) > 0 && len(symbols) <= perSymbolTickers {
		res := make([]*banexg.Ticker, 0, len(symbols))
		for _, sym := range symbols {
			symArgs := utils.SafeParams(args)
			if explicit != "" {
				symArgs[banexg.ParamMarket] = explicit
			}
			t, err := e.FetchTicker(sym, symArgs)
			if err != nil {
				return nil, err
			}
			res = append(res, t)
		}
		return res, nil
	}
	set := banexg.BuildSymbolSet(symbols)
	groups := map[[2]string]bool{}
	for _, m := range e.allMarkets() {
		_, wanted := set[m.Symbol]
		if m.Active && (set == nil && m.Type == marketType || wanted) {
			groups[[2]string{apiCurrency(m), apiKind(m)}] = true
		}
	}
	keys := make([][2]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	var res []*banexg.Ticker
	for _, k := range keys {
		req := utils.SafeParams(args)
		req["currency"], req["kind"] = k[0], k[1]
		items, infos, err := utils.ListOf[TickerRsp](e.RequestData("FetchTickers", MethodGetBookSummary, req))
		if err != nil {
			return nil, err
		}
		tickers := make([]*banexg.Ticker, 0, len(items))
		for i, it := range items {
			if m := e.MarketByID(it.InstrumentName, ""); m != nil && (set != nil || m.Type == marketType) {
				tickers = append(tickers, e.parseTicker(it, infos[i]))
			}
		}
		res = append(res, banexg.FilterTickers(tickers, set)...)
	}
	return res, nil
}

// maxCandles is the point limit of one public/get_tradingview_chart_data call.
const maxCandles = 5000

// FetchOHLCV returns candles ascending. Volume is in the base unit of the chart (coin for inverse and
// option markets), Quote is the USD volume.
func (e *Deribit) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = banexg.PopPriceType(e.Name, args); err != nil {
		return nil, err
	}
	res, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	secs := utils.TFToSecs(timeframe)
	tfMs := int64(secs) * 1000
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	// deribit anchors its 3h and longer candles at 08:00 UTC: build those from hours to open at 00:00 UTC
	if secs >= 3*3600 {
		return e.mergedOHLCV(market, tfMs, since, until, limit, args)
	}
	if limit <= 0 || limit > maxCandles {
		limit = min(maxCandles, 500)
		if since > 0 && until > since {
			limit = maxCandles
		}
	}
	end := until
	if end <= 0 {
		end = e.MilliSeconds()
		if since > 0 {
			end = min(end, since+int64(limit)*tfMs)
		}
	}
	start := since
	if start <= 0 {
		start = end - int64(limit)*tfMs
	}
	args["instrument_name"], args["resolution"] = market.ID, res
	args["start_timestamp"], args["end_timestamp"] = start, end
	raw, err := e.RequestData("FetchOHLCV", MethodGetChart, args)
	if err != nil {
		return nil, err
	}
	var chart ChartRsp
	if err = utils.UnmarshalTo(raw, &chart); err != nil {
		return nil, err
	}
	n := len(chart.Ticks)
	if len(chart.Open) < n || len(chart.High) < n || len(chart.Low) < n || len(chart.Close) < n || len(chart.Volume) < n || len(chart.Cost) < n {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "deribit chart arrays have different lengths")
	}
	klines := make([]*banexg.Kline, 0, n)
	for i := 0; i < n; i++ {
		klines = append(klines, &banexg.Kline{Time: chart.Ticks[i], Open: chart.Open[i], High: chart.High[i],
			Low: chart.Low[i], Close: chart.Close[i], Volume: chart.Volume[i], Quote: chart.Cost[i]})
	}
	if len(klines) > limit {
		klines = klines[len(klines)-limit:]
	}
	return klines, nil
}

// bookDepth picks the smallest depth Deribit offers that covers limit.
func bookDepth(limit int) int {
	if limit <= 0 {
		return 20
	}
	for _, d := range bookDepths {
		if d >= limit {
			return d
		}
	}
	return bookDepths[len(bookDepths)-1]
}

func newBook(market *banexg.Market, ts, changeID int64, asks, bids [][2]float64, limit int) *banexg.OrderBook {
	res := banexg.NewOrderBook(market.Symbol, ts, changeID, asks, bids, limit, limit)
	res.Trim(limit) // the venue serves fixed depth sizes only
	return res
}

func (e *Deribit) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["instrument_name"], args["depth"] = market.ID, bookDepth(limit)
	book, _, err := utils.ItemOf[BookRsp](e.RequestData("FetchOrderBook", MethodGetOrderBook, args))
	if err != nil {
		return nil, err
	}
	return newBook(market, int64(book.Timestamp), book.ChangeID, book.Asks, book.Bids, limit), nil
}

// fundingOf converts ticker fields of a perpetual: funding_8h is the 8 hour rate.
func (e *Deribit) fundingOf(t *TickerRsp, info *banexg.Info) *banexg.FundingRateCur {
	return &banexg.FundingRateCur{
		Symbol:      e.SymbolByID(t.InstrumentName, ""),
		FundingRate: float64(t.Funding8h),
		Timestamp:   int64(t.Timestamp),
		MarkPrice:   float64(t.MarkPrice),
		IndexPrice:  float64(t.IndexPrice),
		Interval:    "8h",
		Info:        info,
	}
}

func (e *Deribit) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	args["instrument_name"] = market.ID
	t, info, err := utils.ItemOf[TickerRsp](e.RequestData("FetchFundingRate", MethodGetTicker, args))
	if err != nil {
		return nil, err
	}
	return e.fundingOf(t, info), nil
}

// FetchFundingRates covers the given perpetuals, or every active perpetual of the market type, with one book
// summary request per settlement currency.
func (e *Deribit) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamMarket)
	set := banexg.BuildSymbolSet(symbols)
	wanted := make(map[string]*banexg.Market) // by venue id
	currencies := make(map[string]bool)
	for _, m := range e.allMarkets() {
		if _, ok := set[m.Symbol]; m.Swap && m.Active && (ok || set == nil && m.Type == marketType) {
			wanted[m.ID] = m
			currencies[m.Settle] = true
		}
	}
	var res []*banexg.FundingRateCur
	for currency := range currencies {
		req := utils.SafeParams(args)
		req["currency"], req["kind"] = currency, "future"
		items, infos, err := utils.ListOf[TickerRsp](e.RequestData("FetchFundingRates", MethodGetBookSummary, req))
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			if m := wanted[it.InstrumentName]; m != nil {
				// summary rows carry their time as creation_timestamp; a perpetual's estimated delivery price is its index
				it.Timestamp, it.IndexPrice = it.Creation, it.Delivery
				cur := e.fundingOf(it, infos[i])
				cur.Symbol = m.Symbol
				res = append(res, cur)
			}
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Symbol < res[j].Symbol })
	return res, nil
}

// FetchFundingRateHistory returns the hourly funding records (interest_8h is the 8 hour rate at that hour),
// ascending. Without since the newest limit records are returned.
func (e *Deribit) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for deribit FetchFundingRateHistory")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	const hourMs = int64(3600 * 1000)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["instrument_name"] = market.ID
	return banexg.FundingBackward(since, until, limit, 100, func(end int64) ([]*banexg.FundingRate, *errs.Error) {
		if end <= 0 {
			end = e.MilliSeconds()
		}
		req := utils.SafeParams(args)
		req["start_timestamp"], req["end_timestamp"] = max(since, end-700*hourMs), end
		items, infos, err := utils.ListOf[FundingItem](e.RequestData("FetchFundingRateHistory", MethodGetFundingHistory, req))
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(items))
		for i, it := range items {
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.Interest8h),
				Timestamp: int64(it.Timestamp), Info: infos[i]})
		}
		return res, nil
	})
}

// mergedOHLCV serves a long timeframe out of 1h candles; since/until/limit mean the same as in FetchOHLCV.
func (e *Deribit) mergedOHLCV(market *banexg.Market, tfMs, since, until int64, limit int, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	const hourMs = int64(3600 * 1000)
	if limit <= 0 {
		limit = 500
	}
	end := until
	if now := e.MilliSeconds(); end <= 0 || end > now {
		end = now
	}
	var start int64
	if since > 0 {
		start = utils.AlignTfMSecs(since+tfMs-1, tfMs)
		end = min(end, start+int64(limit)*tfMs-1)
	} else {
		start = utils.AlignTfMSecs(end, tfMs) - int64(limit-1)*tfMs
	}
	last := utils.AlignTfMSecs(end, tfMs) + tfMs - 1 // the last candle is built from all its hours
	var hours []*banexg.Kline
	for from := start; from <= last; from += maxCandles * hourMs {
		req := utils.SafeParams(args)
		req[banexg.ParamUntil] = min(last, from+maxCandles*hourMs-1)
		req[banexg.ParamMarket] = market.Type
		rows, err := e.FetchOHLCV(market.Symbol, "1h", from, maxCandles, req)
		if err != nil {
			return nil, err
		}
		hours = append(hours, rows...)
	}
	res := banexg.MergeKlines(hours, tfMs)
	res = slices.DeleteFunc(res, func(k *banexg.Kline) bool { return k.Time < start || k.Time > end })
	if len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}
