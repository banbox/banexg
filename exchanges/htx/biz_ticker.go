package htx

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *HTX) listTickers(marketType, id string, args map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if marketType == banexg.MarketSpot {
		// the list's one time is beside `data`, so the envelope is read here
		raw, err := e.RequestData("FetchTickers", MethodSpotGetTickers, args)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Ts   int64           `json:"ts"`
			Data json.RawMessage `json:"data"`
		}
		if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err_)
		}
		var items []*spotTicker
		var infos []*banexg.Info
		if len(rsp.Data) > 0 && string(rsp.Data) != "null" {
			if items, infos, err = utils.DecodeList[spotTicker](rsp.Data); err != nil {
				return nil, err
			}
		}
		res := make([]*banexg.Ticker, 0, len(items))
		for i, it := range items {
			if id == "" || it.Symbol == id {
				res = append(res, parseSpotTicker(e, it, infos[i], rsp.Ts))
			}
		}
		return res, nil
	}
	if id != "" {
		args["contract_code"] = id
	}
	method := MethodInvGetTickers
	if marketType == banexg.MarketLinear {
		method = MethodLinGetTickers
		args["business_type"] = "swap"
	}
	raw, err := e.RequestData("FetchTickers", method, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Ticks json.RawMessage `json:"ticks"`
	}
	if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	ticks, infos, err := utils.DecodeList[linTicker](rsp.Ticks)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(ticks))
	for i, it := range ticks {
		res = append(res, parseLinTicker(e, it, infos[i], marketType))
	}
	return res, nil
}

// parseSpotTicker stamps the row with the venue's time of the list, else the time of the read.
func parseSpotTicker(e *HTX, t *spotTicker, info *banexg.Info, ts int64) *banexg.Ticker {
	if ts <= 0 {
		ts = e.MilliSeconds()
	}
	last, open := float64(t.Close), float64(t.Open)
	res := &banexg.Ticker{
		Symbol: e.SymbolByID(t.Symbol, banexg.MarketSpot), TimeStamp: ts,
		Bid: float64(t.Bid), BidVolume: float64(t.BidSize), Ask: float64(t.Ask), AskVolume: float64(t.AskSize),
		High: float64(t.High), Low: float64(t.Low), Open: open, Close: last, Last: last,
		BaseVolume: float64(t.Amount), QuoteVolume: float64(t.Vol), Info: info,
	}
	fillChange(res)
	return res
}

// parseLinTicker converts a contract ticker; inverse volumes stay in contracts (vol), quote volume is their USD face value.
func parseLinTicker(e *HTX, t *linTicker, info *banexg.Info, marketType string) *banexg.Ticker {
	market := e.MarketByID(t.Code, marketType)
	mul := banexg.SizeMul(market)
	last, open := float64(t.Close), float64(t.Open)
	res := &banexg.Ticker{
		Symbol: e.SymbolByID(t.Code, marketType), TimeStamp: t.Ts,
		High: float64(t.High), Low: float64(t.Low), Open: open, Close: last, Last: last,
		BaseVolume: float64(t.Amount), QuoteVolume: float64(t.Vol), Info: info,
	}
	if market != nil && market.Inverse {
		res.BaseVolume, res.QuoteVolume = float64(t.Vol), banexg.FillCost(market, float64(t.Vol), 0)
	}
	if len(t.Bid) == 2 {
		res.Bid, res.BidVolume = float64(t.Bid[0]), float64(t.Bid[1])*mul
	}
	if len(t.Ask) == 2 {
		res.Ask, res.AskVolume = float64(t.Ask[0]), float64(t.Ask[1])*mul
	}
	fillChange(res)
	return res
}

// fillChange derives Change/Percentage from Open. HTX open (spot /market/tickers and linear batch_merged) is the
// open of the current natural-day candle (UTC+8 day start, equal to the 1day kline open in live checks), not the price
// 24h ago, and no previous close is served, so PreviousClose stays 0.
func fillChange(t *banexg.Ticker) {
	if t.Open > 0 {
		t.Change = t.Last - t.Open
		t.Percentage = t.Change / t.Open * 100
	}
}

func (e *HTX) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tickers, err := e.listTickers(market.Type, market.ID, args)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
	}
	return tickers[0], nil
}

func (e *HTX) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamContract)
	var res []*banexg.Ticker
	for _, mt := range types {
		tickers, err := e.listTickers(mt, "", utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		// the lists carry test and delisted contract codes that are not loaded markets
		tickers = banexg.FilterByMarketType(e.Exchange, tickers, mt, func(t *banexg.Ticker) string { return t.Symbol })
		res = append(res, banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols))...)
	}
	return res, nil
}

func (e *HTX) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	secs, err_ := utils.TFToSecSafe(timeframe)
	if err_ != nil {
		return nil, errs.New(errs.CodeInvalidTimeFrame, err_)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	period, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	if !market.Spot {
		if period = linTimeFrames[timeframe]; period == "" {
			return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "htx contracts do not support timeframe %s", timeframe)
		}
	}
	var served []string
	if market.Swap {
		served = []string{banexg.PriceTypeMark, banexg.PriceTypeIndex, banexg.PriceTypePremiumIndex}
	}
	price, err := banexg.PopPriceType(e.Name, args, served...)
	if err != nil {
		return nil, err
	}
	if price != "" {
		return e.fetchPriceOHLCV(market, price, period, int64(secs)*1000, since, until, limit)
	}
	args["period"] = period
	n := min(limit, 2000)
	if n <= 0 {
		n = 300
	}
	method := MethodSpotGetKline
	if market.Spot {
		args["symbol"] = market.ID
		// spot klines are always the latest `size` bars, so size must reach back to the start of the range
		size, start := n, since
		if start <= 0 && until > 0 {
			start = until - int64(n)*int64(secs)*1000
		}
		if start > 0 {
			size = int(min(2000, max(int64(n), (e.MilliSeconds()-start)/1000/int64(secs)+1)))
		}
		args["size"] = size
	} else {
		method = MethodLinGetKline
		if market.Inverse {
			method = MethodInvGetKline
		}
		args["contract_code"] = market.ID
		if since > 0 || until > 0 {
			from, to := since/1000, until/1000
			// from and to are inclusive and may span at most 2000 bars
			span := int64(min(n, 1999)) * int64(secs)
			if from <= 0 {
				from = to - span
			} else if to <= 0 || to > from+span {
				to = from + span
			}
			args["from"], args["to"] = from, min(to, e.MilliSeconds()/1000)
		} else {
			args["size"] = n
		}
	}
	rows, err := reqKlines(e, method, args)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		k := &banexg.Kline{Time: r.Id * 1000, Open: float64(r.Open), High: float64(r.High), Low: float64(r.Low),
			Close: float64(r.Close), Volume: float64(r.Amount), Quote: float64(r.Vol), TradeNum: int64(r.Count)}
		if market.Linear {
			k.Quote = float64(r.Turn)
		} else if market.Inverse { // volume counts contracts, quote is their USD face value
			k.Volume, k.Quote = float64(r.Vol), banexg.FillCost(market, float64(r.Vol), 0)
		}
		if k.Time >= since && (until <= 0 || k.Time <= until) {
			res = append(res, k)
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

// fetchPriceOHLCV reads mark, index or premium index klines of a swap. These endpoints only return the latest
// `size` (at most 2000) bars, so a range is cut out of them; a start older than that gets the oldest bars retained.
func (e *HTX) fetchPriceOHLCV(market *banexg.Market, price, period string, tfMS, since, until int64, limit int) ([]*banexg.Kline, *errs.Error) {
	methods := map[string][2]string{
		banexg.PriceTypeMark:         {MethodLinGetMarkKline, MethodInvGetMarkKline},
		banexg.PriceTypePremiumIndex: {MethodLinGetPremiumKline, MethodInvGetPremiumKline},
		banexg.PriceTypeIndex:        {MethodGetIndexKline, MethodGetIndexKline},
	}
	method, idKey := methods[price][0], "contract_code"
	if market.Inverse {
		method = methods[price][1]
	}
	if price == banexg.PriceTypeIndex {
		idKey = "symbol"
	}
	size := limit
	if size <= 0 {
		size = 300
	}
	if since > 0 || until > 0 {
		from := since
		if from <= 0 {
			from = until - int64(size)*tfMS
		}
		size = int((e.MilliSeconds()-from)/tfMS) + 1
	}
	size = max(1, min(size, 2000))
	rows, err := reqKlines(e, method, map[string]interface{}{idKey: market.ID, "period": period, "size": size})
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		t := r.Id * 1000
		if t >= since && (until <= 0 || t < until) {
			res = append(res, &banexg.Kline{Time: t, Open: float64(r.Open), High: float64(r.High), Low: float64(r.Low),
				Close: float64(r.Close)})
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

// reqKlines returns the kline rows of a kline response (those carry `data` as a top-level array).
func reqKlines(e *HTX, method string, args map[string]interface{}) ([]*kline, *errs.Error) {
	items, _, err := reqList[kline](e, "FetchOHLCV", method, args)
	return items, err
}

func (e *HTX) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["type"] = "step0"
	method := MethodLinGetDepth
	if market.Spot {
		method = MethodSpotGetDepth
		args["symbol"] = market.ID
		args["depth"] = 20
		for _, d := range []int{5, 10, 20} {
			if limit > 0 && limit <= d {
				args["depth"] = d
				break
			}
		}
	} else {
		args["contract_code"] = market.ID
		if market.Inverse {
			method = MethodInvGetDepth
		}
	}
	raw, err := e.RequestData("FetchOrderBook", method, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Tick depthTick `json:"tick"`
	}
	if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	return toBook(market, &rsp.Tick, limit), nil
}

// toBook converts a depth tick to an OrderBook; contract volumes are converted to base units.
func toBook(market *banexg.Market, t *depthTick, limit int) *banexg.OrderBook {
	mul := banexg.SizeMul(market)
	side := func(levels [][2]float64) [][2]float64 {
		if limit > 0 && len(levels) > limit {
			levels = levels[:limit]
		}
		res := make([][2]float64, len(levels))
		for i, l := range levels {
			res[i] = [2]float64{l[0], l[1] * mul}
		}
		return res
	}
	asks, bids := side(t.Asks), side(t.Bids)
	nonce := t.Ver
	if nonce == 0 {
		nonce = t.Id
	}
	return banexg.NewOrderBook(market.Symbol, t.Ts, nonce, asks, bids, 0, limit)
}

// ---------------------------------- funding ----------------------------------

func parseFunding(e *HTX, f *fundingItem, info *banexg.Info, marketType string) *banexg.FundingRateCur {
	return &banexg.FundingRateCur{
		Symbol:               e.SymbolByID(f.Code, marketType),
		FundingRate:          float64(f.Rate),
		Timestamp:            e.MilliSeconds(),
		FundingTimestamp:     int64(f.Time),
		NextFundingTimestamp: int64(f.NextTime),
		Info:                 info,
	}
}

func (e *HTX) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	rates, err := e.FetchFundingRates([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(rates) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return rates[0], nil
}

// FetchFundingRates queries up to 10 linear contracts per request; no symbols means all active swaps. Inverse swaps
// come from one batch request that always returns every contract.
func (e *HTX) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var ids []string
	inverse := map[string]bool{}
	if len(symbols) == 0 {
		for _, m := range e.GetMarkets() {
			if m.Linear && m.Active {
				ids = append(ids, m.ID)
			} else if m.Inverse && m.Active {
				inverse[m.ID] = true
			}
		}
		slices.Sort(ids)
	}
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		if !m.Linear && !m.Inverse {
			return nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding rate needs a swap contract: %s", sym)
		}
		if m.Inverse {
			inverse[m.ID] = true
		} else {
			ids = append(ids, m.ID)
		}
	}
	var res []*banexg.FundingRateCur
	for chunk := range slices.Chunk(ids, 10) {
		args := utils.SafeParams(params)
		args["contract_code"] = strings.Join(chunk, ",")
		items, infos, err := reqList[fundingItem](e, "FetchFundingRates", MethodLinGetFunding, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseFunding(e, it, infos[i], banexg.MarketLinear))
		}
	}
	if len(inverse) > 0 {
		items, infos, err := reqList[fundingItem](e, "FetchFundingRates", MethodInvGetFunding, utils.SafeParams(params))
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			if inverse[it.Code] {
				res = append(res, parseFunding(e, it, infos[i], banexg.MarketInverse))
			}
		}
	}
	return res, nil
}

func (e *HTX) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Linear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding history needs a linear swap: %s", symbol)
	}
	args["contract_code"] = market.ID
	if since > 0 {
		args["start_time"] = since
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["limit"] = 100
	return banexg.FundingBackward(since, until, limit, 100, func(before int64) ([]*banexg.FundingRate, *errs.Error) {
		req := utils.SafeParams(args)
		if before > 0 {
			req["end_time"] = before
		}
		items, infos, err := reqList[fundingItem](e, "FetchFundingRateHistory", MethodLinGetFundHist, req)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(items))
		for i, it := range items {
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.Rate), Timestamp: int64(it.Time), Info: infos[i]})
		}
		return res, nil
	})
}
