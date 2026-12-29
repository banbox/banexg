package mexc

import (
	"encoding/json"
	"sort"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	maxSpotKlines = 500
	maxFutKlines  = 2000
)

// listTickers fetches tickers of a market type, optionally narrowed to one exchange id.
func (e *MEXC) listTickers(caller, marketType, id string, args map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if id != "" {
		args["symbol"] = id
	}
	if marketType == banexg.MarketSpot {
		raw, err := e.RequestData(caller, MethodSpotGetTicker24h, args)
		if err != nil {
			return nil, err
		}
		items, infos, err := utils.DecodeList[SpotTicker](asList(raw))
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.Ticker, len(items))
		for i, it := range items {
			res[i] = parseSpotTicker(e, it, infos[i])
		}
		return res, nil
	}
	raw, err := e.RequestData(caller, MethodFutGetTicker, args)
	if err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeList[FutTicker](asList(raw))
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(items))
	for i, it := range items {
		if t := parseFutTicker(e, it, infos[i], marketType); t != nil {
			res = append(res, t)
		}
	}
	return res, nil
}

// asList wraps a single JSON object into an array (single-symbol queries answer with an object).
func asList(raw json.RawMessage) json.RawMessage {
	if len(raw) > 0 && raw[0] == '{' {
		return append(append(json.RawMessage{'['}, raw...), ']')
	}
	return raw
}

func (e *MEXC) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tickers, err := e.listTickers("FetchTicker", market.Type, market.ID, args)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
	}
	return tickers[0], nil
}

func (e *MEXC) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamContract)
	var res []*banexg.Ticker
	for _, mt := range types {
		tickers, err := e.listTickers("FetchTickers", mt, "", utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		res = append(res, banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols))...)
	}
	return res, nil
}

func parseSpotTicker(e *MEXC, t *SpotTicker, info *banexg.Info) *banexg.Ticker {
	last := float64(t.LastPrice)
	return &banexg.Ticker{
		Symbol:        e.SymbolByID(t.Symbol, banexg.MarketSpot),
		TimeStamp:     int64(t.CloseTime),
		Bid:           float64(t.BidPrice),
		BidVolume:     float64(t.BidQty),
		Ask:           float64(t.AskPrice),
		AskVolume:     float64(t.AskQty),
		High:          float64(t.HighPrice),
		Low:           float64(t.LowPrice),
		Open:          float64(t.OpenPrice),
		Close:         last,
		Last:          last,
		Change:        float64(t.PriceChange), // last - openPrice (24h rolling)
		Percentage:    float64(t.PriceChangePercent) * 100,
		PreviousClose: float64(t.OpenPrice),
		BaseVolume:    float64(t.Volume),
		QuoteVolume:   float64(t.QuoteVolume),
		Info:          info,
	}
}

// futVolumes maps contract statistics to base volume and quote turnover. The venue serves contracts and "amount",
// which is the quote turnover of linear contracts but the base coin volume of inverse ones.
func futVolumes(market *banexg.Market, contracts, amount float64) (float64, float64) {
	if market.Inverse {
		return amount, banexg.FillCost(market, contracts, 0)
	}
	return mulFloat(contracts, banexg.SizeMul(market)), amount
}

// parseFutTicker converts a contract ticker; nil when the contract is not a known market of the type.
func parseFutTicker(e *MEXC, t *FutTicker, info *banexg.Info, marketType string) *banexg.Ticker {
	market := e.MarketByID(t.Symbol, marketType)
	if market == nil {
		return nil
	}
	last := float64(t.LastPrice)
	baseVol, quoteVol := futVolumes(market, float64(t.Volume24), float64(t.Amount24))
	return &banexg.Ticker{
		Symbol:        market.Symbol,
		TimeStamp:     int64(t.Timestamp),
		Bid:           float64(t.Bid1),
		Ask:           float64(t.Ask1),
		High:          float64(t.High24Price),
		Low:           float64(t.Lower24Price),
		Open:          last - float64(t.RiseFallVal),
		Close:         last,
		Last:          last,
		Change:        float64(t.RiseFallVal),
		Percentage:    float64(t.RiseFallRate) * 100,
		PreviousClose: last - float64(t.RiseFallVal), // base: price at 00:00 UTC+8 (live-checked against Min60 klines), not a 24h roll
		BaseVolume:    baseVol,
		QuoteVolume:   quoteVol,
		MarkPrice:     float64(t.FairPrice),
		IndexPrice:    float64(t.IndexPrice),
		Info:          info,
	}
}

// FetchOHLCV reads klines. Spot requires startTime together with endTime, so a lone since/until is
// completed with the span of limit candles (default and max: 500 spot, 2000 futures).
func (e *MEXC) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	interval, err := e.TimeFrame(timeframe) // both markets support the same set
	if err != nil {
		return nil, err
	}
	maxN := maxSpotKlines
	if !market.Spot {
		interval, maxN = futTimeFrames[timeframe], maxFutKlines
	}
	secs, err_ := utils.TFToSecSafe(timeframe)
	if err_ != nil {
		return nil, errs.New(errs.CodeInvalidTimeFrame, err_)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	var served []string
	if !market.Spot {
		served = []string{banexg.PriceTypeMark, banexg.PriceTypeIndex}
	}
	price, err := banexg.PopPriceType(e.Name, args, served...)
	if err != nil {
		return nil, err
	}
	n := maxN
	if limit > 0 {
		n = min(limit, maxN)
	}
	spanMS := int64(n) * int64(secs) * 1000
	args["symbol"], args["interval"] = market.ID, interval
	if market.Spot {
		if since > 0 && until <= 0 {
			until = since + spanMS
		} else if until > 0 && since <= 0 {
			since = until - spanMS
		}
		if since > 0 {
			args["startTime"], args["endTime"] = since, until
		}
		args["limit"] = n
		raw, err := e.RequestData("FetchOHLCV", MethodSpotGetKlines, args)
		if err != nil {
			return nil, err
		}
		return parseSpotKlines(raw)
	}
	if since > 0 {
		args["start"] = since / 1000
		if until <= 0 && limit > 0 {
			until = since + spanMS
		}
	}
	if until > 0 {
		args["end"] = until / 1000
	}
	method := MethodFutGetKline
	if price == banexg.PriceTypeMark {
		method = MethodFutGetFairKline
	} else if price == banexg.PriceTypeIndex {
		method = MethodFutGetIndexKline
	}
	raw, err := e.RequestData("FetchOHLCV", method, args)
	if err != nil {
		return nil, err
	}
	klines, err := parseFutKlines(raw, market)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(klines) > limit {
		if since > 0 {
			klines = klines[:limit]
		} else {
			klines = klines[len(klines)-limit:]
		}
	}
	return klines, nil
}

func parseSpotKlines(raw json.RawMessage) ([]*banexg.Kline, *errs.Error) {
	var rows [][]json.RawMessage
	if err := utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		if len(r) < 8 { // [openTime, o, h, l, c, baseVol, closeTime, quoteVol]
			continue
		}
		f := func(i int) float64 {
			var n utils.Num
			_ = n.UnmarshalJSON(r[i])
			return float64(n)
		}
		res = append(res, &banexg.Kline{Time: int64(f(0)), Open: f(1), High: f(2), Low: f(3), Close: f(4), Volume: f(5), Quote: f(7)})
	}
	return res, nil
}

func parseFutKlines(raw json.RawMessage, market *banexg.Market) ([]*banexg.Kline, *errs.Error) {
	var k FutKline
	if err := utils.UnmarshalTo(raw, &k); err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(k.Time))
	for i, t := range k.Time {
		if i >= len(k.Open) || i >= len(k.Close) || i >= len(k.High) || i >= len(k.Low) || i >= len(k.Vol) || i >= len(k.Amount) {
			break
		}
		volume, quote := futVolumes(market, float64(k.Vol[i]), float64(k.Amount[i]))
		res = append(res, &banexg.Kline{Time: int64(t) * 1000, Open: float64(k.Open[i]), High: float64(k.High[i]),
			Low: float64(k.Low[i]), Close: float64(k.Close[i]), Volume: volume, Quote: quote})
	}
	return res, nil
}

func (e *MEXC) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	if market.Spot {
		if limit > 0 {
			args["limit"] = min(limit, 5000)
		}
		book, _, err := banexg.RequestItem[SpotBook](e.Exchange, "FetchOrderBook", MethodSpotGetDepth, args)
		if err != nil {
			return nil, err
		}
		parse := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
		return toBook(market, int64(book.Timestamp), int64(book.LastUpdateId),
			utils.ParseBookSide(book.Asks, parse), utils.ParseBookSide(book.Bids, parse), limit), nil
	}
	if limit > 0 {
		args["limit"] = limit
	}
	book, _, err := banexg.RequestItem[FutBook](e.Exchange, "FetchOrderBook", MethodFutGetDepth, args)
	if err != nil {
		return nil, err
	}
	mul := banexg.SizeMul(market)
	side := func(levels [][]utils.Num) [][2]float64 {
		res := make([][2]float64, 0, len(levels))
		for _, l := range levels {
			if len(l) >= 2 { // [price, contracts, orders]
				res = append(res, [2]float64{float64(l[0]), float64(l[1]) * mul})
			}
		}
		return res
	}
	return toBook(market, int64(book.Timestamp), int64(book.Version), side(book.Asks), side(book.Bids), limit), nil
}

func toBook(market *banexg.Market, ts, nonce int64, asks, bids [][2]float64, limit int) *banexg.OrderBook {
	return banexg.NewOrderBook(market.Symbol, ts, nonce, asks, bids, 0, limit)
}

func parseFundingRate(e *MEXC, f *FutFunding, info *banexg.Info, marketType string) *banexg.FundingRateCur {
	intv := ""
	if f.CollectCycle > 0 {
		intv = strconv.Itoa(int(f.CollectCycle)) + "h"
	}
	return &banexg.FundingRateCur{
		Symbol:           e.SymbolByID(f.Symbol, marketType),
		FundingRate:      float64(f.FundingRate),
		Timestamp:        int64(f.Timestamp),
		MarkPrice:        float64(f.FairPrice),
		IndexPrice:       float64(f.IdxPrice),
		FundingTimestamp: int64(f.NextSettleTime),
		Interval:         intv,
		Info:             info,
	}
}

func (e *MEXC) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	args["symbol"] = market.ID
	f, info, err := banexg.RequestItem[FutFunding](e.Exchange, "FetchFundingRate", MethodFutGetFunding, args)
	if err != nil {
		return nil, err
	}
	return parseFundingRate(e, f, info, market.Type), nil
}

func (e *MEXC) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	_, explicit := args[banexg.ParamMarket] // ArgsMarketTypes pops it
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	if !explicit && len(symbols) == 0 {
		types = []string{banexg.MarketLinear, banexg.MarketInverse} // funding only exists on contracts
	}
	set := banexg.BuildSymbolSet(symbols)
	items, infos, err := requestRows[FutFunding](e, "FetchFundingRates", MethodFutGetFundings, nil)
	if err != nil {
		return nil, err
	}
	var res []*banexg.FundingRateCur
	for _, mt := range types {
		if !isFuturesType(mt) {
			continue
		}
		for i, f := range items {
			if e.MarketByID(f.Symbol, mt) == nil {
				continue
			}
			cur := parseFundingRate(e, f, infos[i], mt)
			if _, ok := set[cur.Symbol]; set == nil || ok {
				res = append(res, cur)
			}
		}
	}
	return res, nil
}

// FetchFundingRateHistory pages backwards (newest first) until since is covered or limit is reached.
func (e *MEXC) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for mexc FetchFundingRateHistory")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if limit <= 0 && since <= 0 {
		limit = pageSize
	}
	args["symbol"], args["page_size"] = market.ID, pageSize
	var res []*banexg.FundingRate
	for page := 1; ; page++ {
		args["page_num"] = page
		items, infos, err := requestRows[FutFundingRec](e, "FetchFundingRateHistory", MethodFutGetFundingHist, args)
		if err != nil {
			return nil, err
		}
		reached := false
		for i, it := range items {
			ts := int64(it.SettleTime)
			if since > 0 && ts < since {
				reached = true
				continue
			}
			if until > 0 && ts > until {
				continue
			}
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.FundingRate), Timestamp: ts, Info: infos[i]})
		}
		if len(items) < pageSize || reached || since <= 0 && limit > 0 && len(res) >= limit {
			break
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
