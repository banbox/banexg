package gate

import (
	"encoding/json"
	"sort"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// listTickers fetches tickers of a market type, optionally narrowed to one exchange id.
func (e *Gate) listTickers(caller, marketType, id string, args map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	method, idKey := MethodSpotGetTickers, "currency_pair"
	if marketType != banexg.MarketSpot {
		settle, err := settleOfType(marketType)
		if err != nil {
			return nil, err
		}
		args["settle"] = settle
		method, idKey = MethodFutGetTickers, "contract"
	}
	if id != "" {
		args[idKey] = id
	}
	items, infos, err := banexg.RequestList[Ticker](e.Exchange, caller, method, args)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(items))
	for i, it := range items {
		res = append(res, parseTicker(e, it, infos[i], marketType))
	}
	return res, nil
}

func (e *Gate) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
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

func (e *Gate) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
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

func parseTicker(e *Gate, t *Ticker, info *banexg.Info, marketType string) *banexg.Ticker {
	id := t.CurrencyPair
	if id == "" {
		id = t.Contract
	}
	market := e.MarketByID(id, marketType)
	symbol := id
	if market != nil {
		symbol = market.Symbol
	}
	last := float64(t.Last)
	open := last / (1 + float64(t.ChangePercentage)/100)
	change := last - open
	if t.ChangePrice != 0 {
		change, open = float64(t.ChangePrice), last-float64(t.ChangePrice)
	}
	baseVol, quoteVol := float64(t.BaseVolume), float64(t.QuoteVolume)
	if marketType != banexg.MarketSpot {
		baseVol, quoteVol = float64(t.Volume24hBase), float64(t.Volume24hQuote)
	}
	mul := banexg.SizeMul(market)
	return &banexg.Ticker{
		Symbol:        symbol,
		TimeStamp:     e.MilliSeconds(),
		Bid:           float64(t.HighestBid),
		BidVolume:     float64(t.HighestSize) * mul,
		Ask:           float64(t.LowestAsk),
		AskVolume:     float64(t.LowestSize) * mul,
		High:          float64(t.High24h),
		Low:           float64(t.Low24h),
		Open:          open,
		PreviousClose: open, // 24h-ago price implied by change_percentage / change_price
		Close:         last,
		Last:          last,
		Change:        change,
		Percentage:    float64(t.ChangePercentage),
		BaseVolume:    baseVol,
		QuoteVolume:   quoteVol,
		MarkPrice:     float64(t.MarkPrice),
		IndexPrice:    float64(t.IndexPrice),
		Info:          info,
	}
}

// maxHistoryPoints is how far back gate serves candles of one interval, counted in points from now.
const maxHistoryPoints = 10000

// FetchOHLCV supports params[banexg.ParamPriceType] = "mark" | "index" for futures price klines.
func (e *Gate) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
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
	interval, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	args["interval"] = interval
	id := market.ID
	if price != "" {
		id = price + "_" + id
	}
	method, idKey := MethodSpotGetCandles, "currency_pair"
	if !market.Spot {
		if args["settle"], err = settleOf(market); err != nil {
			return nil, err
		}
		method, idKey = MethodFutGetCandles, "contract"
	}
	args[idKey] = id
	// from/to and limit are mutually exclusive; a window holds at most 1000 (spot) / 1999 (contract) points
	maxN := 1000
	if !market.Spot {
		maxN = 1999
	}
	n := min(limit, maxN)
	if n <= 0 {
		n = maxN
		if since <= 0 && until <= 0 {
			n = 100
		}
	}
	if since > 0 || until > 0 {
		from, to := since/1000, until/1000
		// only the latest 10000 points are served and older requests are refused: start at the oldest one instead
		if oldest := e.MilliSeconds()/1000 - candleHistory*int64(secs); from > 0 && from < oldest || from <= 0 && to-int64(n-1)*int64(secs) < oldest {
			if to > 0 && to < oldest {
				return []*banexg.Kline{}, nil
			}
			from = oldest
		}
		if from > 0 && (to <= 0 || to > from+int64(n-1)*int64(secs)) {
			to = from + int64(n-1)*int64(secs)
		} else if from <= 0 {
			from = to - int64(n-1)*int64(secs)
		}
		// gate rejects candles older than its 10000 point horizon; like a listing date, it bounds the history
		if oldest := e.MilliSeconds()/1000 - (maxHistoryPoints-1)*int64(secs); from < oldest {
			if to < oldest {
				return []*banexg.Kline{}, nil
			}
			from = oldest
		}
		args["from"], args["to"] = from, max(from, min(to, e.MilliSeconds()/1000)) // keep `to` out of the future
	} else {
		args["limit"] = n
	}
	raw, err := e.RequestData("FetchOHLCV", method, args)
	if err != nil {
		return nil, err
	}
	if market.Spot {
		return parseSpotKlines(raw)
	}
	return parseFutKlines(raw, market)
}

func parseSpotKlines(raw json.RawMessage) ([]*banexg.Kline, *errs.Error) {
	var rows [][]string
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 { // [t, quoteVol, close, high, low, open, baseVol, closed]
			continue
		}
		f := func(i int) float64 { v, _ := strconv.ParseFloat(r[i], 64); return v }
		res = append(res, &banexg.Kline{Time: int64(f(0)) * 1000, Open: f(5), High: f(3), Low: f(4), Close: f(2), Volume: f(6), Quote: f(1)})
	}
	return res, nil
}

func parseFutKlines(raw json.RawMessage, market *banexg.Market) ([]*banexg.Kline, *errs.Error) {
	var rows []FutCandle
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	res := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		res = append(res, futCandleToKline(&r, market))
	}
	return res, nil
}

func futCandleToKline(r *FutCandle, market *banexg.Market) *banexg.Kline {
	k := &banexg.Kline{Time: int64(r.T) * 1000, Open: float64(r.O), High: float64(r.H), Low: float64(r.L),
		Close: float64(r.C), Volume: float64(r.V) * banexg.SizeMul(market), Quote: float64(r.Sum)}
	if k.Quote == 0 {
		k.Quote = float64(r.A) // contract candle pushes name the turnover "a"
	}
	if market.Inverse { // v counts 1 USD contracts and no coin volume is served
		k.Quote = banexg.FillCost(market, float64(r.V), 0)
		k.Volume = banexg.EstBaseVolume(k.Quote, k.High, k.Low, k.Close)
	}
	return k
}

func (e *Gate) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["with_id"] = true
	if market.Spot {
		args["currency_pair"] = market.ID
		if limit > 0 {
			args["limit"] = min(limit, 1000)
		}
		book, _, err := banexg.RequestItem[SpotBook](e.Exchange, "FetchOrderBook", MethodSpotGetBook, args)
		if err != nil {
			return nil, err
		}
		return parseSpotBook(market, book, limit), nil
	}
	if args["settle"], err = settleOf(market); err != nil {
		return nil, err
	}
	args["contract"] = market.ID
	if limit > 0 {
		args["limit"] = min(limit, 300)
	}
	book, _, err := banexg.RequestItem[FutBook](e.Exchange, "FetchOrderBook", MethodFutGetBook, args)
	if err != nil {
		return nil, err
	}
	return parseFutBook(market, book, limit), nil
}

func toBook(market *banexg.Market, ts int64, nonce int64, asks, bids [][2]float64, limit int) *banexg.OrderBook {
	return banexg.NewOrderBook(market.Symbol, ts, nonce, asks, bids, 0, limit)
}

func parseSpotBook(market *banexg.Market, b *SpotBook, limit int) *banexg.OrderBook {
	parse := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
	ts := int64(b.Current)
	if ts == 0 {
		ts = int64(b.T)
	}
	return toBook(market, ts, int64(b.Id), utils.ParseBookSide(b.Asks, parse), utils.ParseBookSide(b.Bids, parse), limit)
}

func parseFutBook(market *banexg.Market, b *FutBook, limit int) *banexg.OrderBook {
	mul := banexg.SizeMul(market)
	side := func(levels []BookLevel) [][2]float64 {
		res := make([][2]float64, 0, len(levels))
		for _, l := range levels {
			res = append(res, [2]float64{float64(l.P), float64(l.S) * mul})
		}
		return res
	}
	ts := int64(float64(b.Current) * 1000) // REST current is in seconds with fraction
	if b.T > 0 {
		ts = int64(b.T)
	}
	return toBook(market, ts, int64(b.Id), side(b.Asks), side(b.Bids), limit)
}

func (e *Gate) fetchContracts(marketType, contract string) ([]*Contract, []*banexg.Info, *errs.Error) {
	settle, err := settleOfType(marketType)
	if err != nil {
		return nil, nil, err
	}
	args := map[string]interface{}{"settle": settle}
	if contract == "" {
		return banexg.RequestList[Contract](e.Exchange, "FetchFundingRates", MethodFutGetContracts, args)
	}
	args["contract"] = contract
	c, info, err := banexg.RequestItem[Contract](e.Exchange, "FetchFundingRate", MethodFutGetContract, args)
	if err != nil {
		return nil, nil, err
	}
	return []*Contract{c}, []*banexg.Info{info}, nil
}

func parseFundingRate(e *Gate, c *Contract, info *banexg.Info, marketType string) *banexg.FundingRateCur {
	intv := ""
	if c.FundingInterval > 0 {
		intv = strconv.Itoa(int(c.FundingInterval)/3600) + "h"
	}
	return &banexg.FundingRateCur{
		Symbol:           e.SymbolByID(c.Name, marketType),
		FundingRate:      float64(c.FundingRate),
		Timestamp:        e.MilliSeconds(),
		MarkPrice:        float64(c.MarkPrice),
		IndexPrice:       float64(c.IndexPrice),
		FundingTimestamp: secToMs(c.FundingNextApply),
		Interval:         intv,
		Info:             info,
	}
}

func (e *Gate) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	items, infos, err := e.fetchContracts(market.Type, market.ID)
	if err != nil {
		return nil, err
	}
	return parseFundingRate(e, items[0], infos[0], market.Type), nil
}

func (e *Gate) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.FundingRateCur
	for _, mt := range types {
		items, infos, err := e.fetchContracts(mt, "")
		if err != nil {
			return nil, err
		}
		for i, c := range items {
			cur := parseFundingRate(e, c, infos[i], mt)
			if _, ok := set[cur.Symbol]; set == nil || ok {
				res = append(res, cur)
			}
		}
	}
	return res, nil
}

// FetchFundingRateHistory pages backwards (Gate returns newest first) until since is covered.
func (e *Gate) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for gate FetchFundingRateHistory")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Swap {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "funding rate only supports perpetual contracts")
	}
	if args["settle"], err = settleOf(market); err != nil {
		return nil, err
	}
	args["contract"] = market.ID
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	const pageLimit = 1000
	if limit <= 0 && since <= 0 {
		limit = 100
	}
	args["limit"] = pageLimit
	if since > 0 {
		// a from older than 180 days is refused: start at the oldest served record instead
		since = max(since, e.MilliSeconds()-fundingHistoryMs)
		if until > 0 && until < since {
			return []*banexg.FundingRate{}, nil
		}
		args["from"] = since / 1000
	}
	if until > 0 {
		args["to"] = until / 1000
	}
	var res []*banexg.FundingRate
	for {
		items, infos, err := banexg.RequestList[FundingRecord](e.Exchange, "FetchFundingRateHistory", MethodFutGetFunding, args)
		if err != nil {
			return nil, err
		}
		oldest := int64(0)
		for i, it := range items {
			ts := int64(it.T)
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(it.R), Timestamp: ts * 1000, Info: infos[i]})
			if oldest == 0 || ts < oldest {
				oldest = ts
			}
		}
		if len(items) < pageLimit || since <= 0 || (limit > 0 && len(res) >= limit) {
			break
		}
		args["to"] = oldest - 1
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

const (
	candleHistory    = 9990                                // venue limit is 10000 points; the margin covers the request delay
	fundingHistoryMs = int64(180*24*3600*1000 - 3600*1000) // 180 days, less an hour of margin
)
