package kraken

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func idsOf(e *Kraken, symbols []string, marketType string) []string {
	var ids []string
	for _, sym := range symbols {
		if m, err := e.GetMarket(sym); err == nil && m.Type == marketType {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// listTickers fetches the tickers of a market type; ids narrows Spot requests (Futures always returns all).
func (e *Kraken) listTickers(caller, marketType string, ids []string) ([]*banexg.Ticker, *errs.Error) {
	if marketType == banexg.MarketSpot {
		args := map[string]interface{}{}
		if len(ids) > 0 {
			args["pair"] = strings.Join(ids, ",")
		}
		raw, err := e.RequestData(caller, MethodSpotTicker, args)
		if err != nil {
			return nil, err
		}
		items, infos, err := decodeMap[SpotTicker](raw)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.Ticker, 0, len(items))
		for _, key := range slices.Sorted(maps.Keys(items)) {
			if m := e.marketByID(key, marketType); m != nil {
				res = append(res, parseSpotTicker(m, items[key], infos[key], e.MilliSeconds()))
			}
		}
		return res, nil
	}
	items, err := e.futTickers(caller)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(items))
	for _, it := range items {
		if m := e.marketByID(it.Symbol, marketType); m != nil {
			res = append(res, parseFutTicker(m, it))
		}
	}
	return res, nil
}

func (e *Kraken) futTickers(caller string) ([]*FutTicker, *errs.Error) {
	rsp, err := requestTo[struct {
		Tickers []*FutTicker `json:"tickers"`
	}](e, caller, MethodFutTickers, nil)
	if err != nil {
		return nil, err
	}
	return rsp.Tickers, nil
}

func (e *Kraken) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var ids []string
	if market.Spot {
		ids = []string{market.ID}
	}
	tickers, err := e.listTickers("FetchTicker", market.Type, ids)
	if err != nil {
		return nil, err
	}
	for _, t := range tickers {
		if t.Symbol == market.Symbol {
			return t, nil
		}
	}
	return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
}

func (e *Kraken) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Ticker
	for _, mt := range types {
		tickers, err := e.listTickers("FetchTickers", mt, idsOf(e, symbols, mt))
		if err != nil {
			return nil, err
		}
		res = append(res, banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols))...)
	}
	return res, nil
}

func at(a []utils.Num, i int) float64 {
	if i < len(a) {
		return float64(a[i])
	}
	return 0
}

// parseSpotTicker uses the rolling last-24h values (index 1); "o" is today's open (since 00:00 UTC).
func parseSpotTicker(m *banexg.Market, t *SpotTicker, info *banexg.Info, ts int64) *banexg.Ticker {
	last, open := at(t.C, 0), float64(t.O)
	baseVol, vwap := at(t.V, 1), at(t.P, 1)
	tk := &banexg.Ticker{
		Symbol:        m.Symbol,
		TimeStamp:     ts,
		Bid:           at(t.B, 0),
		BidVolume:     at(t.B, 2),
		Ask:           at(t.A, 0),
		AskVolume:     at(t.A, 2),
		High:          at(t.H, 1),
		Low:           at(t.L, 1),
		Open:          open,
		PreviousClose: open, // `o` is the opening price of the current UTC day, not a 24h rolling price
		Close:         last,
		Last:          last,
		Vwap:          vwap,
		BaseVolume:    baseVol,
		QuoteVolume:   baseVol * vwap,
		Info:          info,
	}
	if open > 0 {
		tk.Change, tk.Percentage = last-open, (last-open)/open*100
	}
	return tk
}

func parseFutTicker(m *banexg.Market, t *FutTicker) *banexg.Ticker {
	ts := utils.ParseTimeMs(t.LastTime)
	return &banexg.Ticker{
		Symbol:        m.Symbol,
		TimeStamp:     ts,
		Bid:           float64(t.Bid),
		BidVolume:     float64(t.BidSize),
		Ask:           float64(t.Ask),
		AskVolume:     float64(t.AskSize),
		High:          float64(t.High24h),
		Low:           float64(t.Low24h),
		Open:          float64(t.Open24h),
		PreviousClose: float64(t.Open24h), // 24h rolling
		Close:         float64(t.Last),
		Last:          float64(t.Last),
		Change:        float64(t.Last - t.Open24h), // change24h is rounded to 2 decimals: recompute
		Percentage:    pctOf(float64(t.Last), float64(t.Open24h)),
		Vwap:          float64(t.Vwap24h),
		BaseVolume:    float64(t.Vol24h),
		QuoteVolume:   float64(t.VolumeQuote),
		MarkPrice:     float64(t.MarkPrice),
		IndexPrice:    float64(t.IndexPrice),
	}
}

// FetchOHLCV supports params[banexg.ParamPriceType] = "mark" | "index" for futures price candles. Spot returns at most
// the latest 720 candles (the last one is still open); futures returns up to 2000 per call.
func (e *Kraken) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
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
	var klines []*banexg.Kline
	if market.Spot {
		klines, err = e.spotOHLC(market, timeframe, since, args)
	} else {
		klines, err = e.futOHLC(market, timeframe, since, until, limit, price, args)
	}
	if err != nil {
		return nil, err
	}
	if until > 0 {
		n := sort.Search(len(klines), func(i int) bool { return klines[i].Time > until })
		klines = klines[:n]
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

func (e *Kraken) spotOHLC(market *banexg.Market, timeframe string, since int64, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	intv, ok := spotIntervals[timeframe]
	if !ok {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kraken spot does not support timeframe %s", timeframe)
	}
	args["pair"], args["interval"] = market.ID, intv
	if since > 0 {
		args["since"] = since/1000 - 1 // `since` is exclusive
	}
	raw, err := e.RequestData("FetchOHLCV", MethodSpotOHLC, args)
	if err != nil {
		return nil, err
	}
	var rows map[string]json.RawMessage
	if err = utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, err
	}
	var klines []*banexg.Kline
	for key, row := range rows {
		if key == "last" {
			continue
		}
		var items [][]json.RawMessage // [time, o, h, l, c, vwap, volume, count]
		if err = utils.UnmarshalTo(row, &items); err != nil {
			return nil, err
		}
		for _, it := range items {
			if len(it) < 8 {
				continue
			}
			var v [8]utils.Num
			for i := range v {
				if err = utils.UnmarshalTo(it[i], &v[i]); err != nil {
					return nil, err
				}
			}
			klines = append(klines, &banexg.Kline{Time: int64(v[0]) * 1000, Open: float64(v[1]), High: float64(v[2]), Low: float64(v[3]),
				Close: float64(v[4]), Volume: float64(v[6]), Quote: float64(v[6] * v[5]), TradeNum: int64(v[7])})
		}
	}
	return klines, nil
}

func (e *Kraken) futOHLC(market *banexg.Market, timeframe string, since, until int64, limit int, price string, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	if !futResolutions[timeframe] {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kraken futures does not support timeframe %s", timeframe)
	}
	tick := "trade"
	switch price {
	case "":
	case "mark":
		tick = "mark"
	case "index":
		tick = "spot"
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "kraken futures price must be mark or index, got %q", price)
	}
	args["tick"], args["symbol"], args["resolution"] = tick, market.ID, timeframe
	if since > 0 {
		args["from"] = since / 1000
		if until > 0 {
			args["to"] = until / 1000
		}
	} else {
		args["count"] = min(max(limit, 100), 2000)
	}
	rsp, err := requestTo[struct {
		Candles []FutCandle `json:"candles"`
	}](e, "FetchOHLCV", MethodFutCandles, args)
	if err != nil {
		return nil, err
	}
	klines := make([]*banexg.Kline, len(rsp.Candles))
	for i, c := range rsp.Candles {
		klines[i] = &banexg.Kline{Time: c.Time, Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low),
			Close: float64(c.Close), Volume: float64(c.Volume)}
	}
	return klines, nil
}

func (e *Kraken) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Spot {
		args["pair"] = market.ID
		if limit > 0 {
			args["count"] = min(limit, 500)
		}
		raw, err := e.RequestData("FetchOrderBook", MethodSpotDepth, args)
		if err != nil {
			return nil, err
		}
		var books map[string]SpotBook
		if err = utils.UnmarshalTo(raw, &books); err != nil {
			return nil, err
		}
		for _, b := range books {
			asks, bids := levels(b.Asks), levels(b.Bids)
			ts := int64(0)
			for _, side := range [][][]utils.Num{b.Asks, b.Bids} {
				for _, l := range side {
					ts = max(ts, int64(at(l, 2))*1000)
				}
			}
			return toBook(market, ts, asks, bids, limit), nil
		}
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty order book result")
	}
	args["symbol"] = market.ID
	var rsp struct {
		OrderBook struct {
			Asks [][]utils.Num `json:"asks"`
			Bids [][]utils.Num `json:"bids"`
		} `json:"orderBook"`
		ServerTime string `json:"serverTime"`
	}
	raw, err := e.RequestData("FetchOrderBook", MethodFutBook, args)
	if err != nil {
		return nil, err
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	return toBook(market, utils.ParseTimeMs(rsp.ServerTime), levels(rsp.OrderBook.Asks), levels(rsp.OrderBook.Bids), limit), nil
}

func levels(rows [][]utils.Num) [][2]float64 {
	res := make([][2]float64, 0, len(rows))
	for _, r := range rows {
		if len(r) >= 2 {
			res = append(res, [2]float64{float64(r[0]), float64(r[1])})
		}
	}
	return res
}

// toBook builds an order book keeping the best `limit` levels per side (all when limit <= 0).
func toBook(market *banexg.Market, ts int64, asks, bids [][2]float64, limit int) *banexg.OrderBook {
	da, db := len(asks), len(bids)
	if limit > 0 {
		da, db = limit, limit
	}
	return &banexg.OrderBook{
		Symbol:    market.Symbol,
		TimeStamp: ts,
		Asks:      banexg.NewOdBookSide(false, da, asks),
		Bids:      banexg.NewOdBookSide(true, db, bids),
		Limit:     limit,
	}
}

// FetchFundingRate reads the futures ticker: Kraken funding is hourly and relativeFundingRate is the
// per-hour rate as a fraction of price.
func (e *Kraken) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rates, err := e.fundingRates(market.Symbol)
	if err != nil {
		return nil, err
	}
	if len(rates) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return rates[0], nil
}

func (e *Kraken) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	if _, _, err := e.LoadArgsMarketType(args, symbols...); err != nil {
		return nil, err
	}
	return e.fundingRates(symbols...)
}

func (e *Kraken) fundingRates(symbols ...string) ([]*banexg.FundingRateCur, *errs.Error) {
	for _, sym := range symbols {
		if m, err := e.GetMarket(sym); err != nil {
			return nil, err
		} else if !m.Swap {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts: %s", sym)
		}
	}
	items, err := e.futTickers("FetchFundingRates")
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.FundingRateCur
	for _, it := range items {
		m := e.marketByID(it.Symbol, banexg.MarketLinear)
		if m == nil || !m.Swap {
			continue
		}
		if _, ok := set[m.Symbol]; len(set) > 0 && !ok {
			continue
		}
		res = append(res, &banexg.FundingRateCur{
			Symbol:          m.Symbol,
			FundingRate:     float64(it.RelativeFundingRate),
			NextFundingRate: float64(it.RelativeFundingRatePredicted),
			Timestamp:       e.MilliSeconds(),
			MarkPrice:       float64(it.MarkPrice),
			IndexPrice:      float64(it.IndexPrice),
			Interval:        "1h",
		})
	}
	return res, nil
}

// FetchFundingRateHistory returns hourly rates in ascending order; the endpoint returns the whole history.
func (e *Kraken) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for kraken FetchFundingRateHistory")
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
	rsp, err := requestTo[struct {
		Rates []json.RawMessage `json:"rates"`
	}](e, "FetchFundingRateHistory", MethodFutFunding, args)
	if err != nil {
		return nil, err
	}
	var res []*banexg.FundingRate
	for _, row := range rsp.Rates {
		var r FutFundingRate
		if err = utils.UnmarshalTo(row, &r); err != nil {
			return nil, err
		}
		ts := utils.ParseTimeMs(r.Timestamp)
		if ts < since || until > 0 && ts > until {
			continue
		}
		fr := &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(r.RelativeFundingRate), Timestamp: ts}
		_ = json.Unmarshal(row, &fr.Info)
		res = append(res, fr)
	}
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

// pctOf is the percentage change from base to last (0 without a base).
func pctOf(last, base float64) float64 {
	if base <= 0 {
		return 0
	}
	return (last - base) / base * 100
}
