package backpack

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// listTickers fetches the tickers of the given market types; perpetual tickers carry mark and index prices.
func (e *Backpack) listTickers(caller string, marketTypes []string, symbol string) ([]*banexg.Ticker, *errs.Error) {
	var res []*banexg.Ticker
	for _, mt := range marketTypes {
		apiType, err := apiMarketType(mt)
		if err != nil {
			return nil, err
		}
		var items []*Ticker
		var infos []*banexg.Info
		if symbol != "" {
			var it *Ticker
			var info *banexg.Info
			if it, info, err = banexg.RequestItem[Ticker](e.Exchange, caller, MethodGetTicker, map[string]interface{}{"symbol": symbol}); err == nil {
				items, infos = []*Ticker{it}, []*banexg.Info{info}
			}
		} else {
			items, infos, err = banexg.RequestList[Ticker](e.Exchange, caller, MethodGetTickers, map[string]interface{}{"marketType": []string{apiType}})
		}
		if err != nil {
			return nil, err
		}
		marks := map[string]*MarkPrice{}
		if mt == banexg.MarketLinear {
			if marks, err = e.markPrices(caller, symbol); err != nil {
				return nil, err
			}
		}
		for i, it := range items {
			res = append(res, parseTicker(e, it, infos[i], marks[it.Symbol]))
		}
	}
	return res, nil
}

// markPrices returns the perpetual mark/index prices and funding rates by symbol id (all, or one symbol).
func (e *Backpack) markPrices(caller, symbol string) (map[string]*MarkPrice, *errs.Error) {
	args := map[string]interface{}{}
	if symbol != "" {
		args["symbol"] = symbol
	}
	items, _, err := banexg.RequestList[MarkPrice](e.Exchange, caller, MethodGetMarkPrices, args)
	if err != nil {
		return nil, err
	}
	res := make(map[string]*MarkPrice, len(items))
	for _, it := range items {
		res[it.Symbol] = it
	}
	return res, nil
}

func (e *Backpack) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tickers, err := e.listTickers("FetchTicker", []string{market.Type}, market.ID)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty ticker result")
	}
	return tickers[0], nil
}

func (e *Backpack) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := utils.SafeParams(params)
	types, err := e.ArgsMarketTypes(args, symbols)
	if err != nil {
		return nil, err
	}
	tickers, err := e.listTickers("FetchTickers", types, "")
	if err != nil {
		return nil, err
	}
	return banexg.FilterTickers(tickers, banexg.BuildSymbolSet(symbols)), nil
}

// parseTicker: Backpack tickers carry no bid/ask; priceChangePercent is a fraction.
func parseTicker(e *Backpack, t *Ticker, info *banexg.Info, mark *MarkPrice) *banexg.Ticker {
	res := &banexg.Ticker{
		Symbol:        e.symbolOf(t.Symbol),
		TimeStamp:     e.MilliSeconds(),
		High:          float64(t.High),
		Low:           float64(t.Low),
		Open:          float64(t.FirstPrice),
		PreviousClose: float64(t.FirstPrice), // 24h rolling
		Close:         float64(t.LastPrice),
		Last:          float64(t.LastPrice),
		Change:        float64(t.PriceChange),
		Percentage:    float64(t.PriceChangePercent) * 100,
		BaseVolume:    float64(t.Volume),
		QuoteVolume:   float64(t.QuoteVolume),
		Info:          info,
	}
	if mark != nil {
		res.MarkPrice, res.IndexPrice = float64(mark.MarkPrice), float64(mark.IndexPrice)
	}
	return res
}

// FetchOHLCV supports params[banexg.ParamPriceType] = "mark" | "index" | "last" (default) and params[until] (ms).
// One request spans at most 2000 candles; without since the newest `limit` (default 100) candles are returned.
func (e *Backpack) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	secs, err_ := utils.TFToSecSafe(timeframe)
	if err_ != nil {
		return nil, errs.New(errs.CodeInvalidTimeFrame, err_)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	n := min(limit, maxKlines)
	if n <= 0 {
		n = 100
		if since > 0 {
			n = maxKlines
		}
	}
	step, now := int64(secs), e.MilliSeconds()/1000
	end := now
	if until > 0 {
		end = min(until/1000, now)
	}
	start := end - int64(n)*step
	if since > 0 {
		start = since / 1000
		end = min(end, start+int64(n)*step)
	}
	interval, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	req := map[string]interface{}{"symbol": market.ID, "interval": interval, "startTime": start, "endTime": end}
	var served []string
	if !market.Spot {
		served = []string{banexg.PriceTypeMark, banexg.PriceTypeIndex}
	}
	price, err := banexg.PopPriceType(e.Name, args, served...)
	if err != nil {
		return nil, err
	}
	if price != "" {
		req["priceType"] = strings.ToUpper(price[:1]) + price[1:]
	}
	items, _, err := banexg.RequestList[Kline](e.Exchange, "FetchOHLCV", MethodGetKlines, req)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(items))
	for _, it := range items {
		res = append(res, &banexg.Kline{Time: parseTime(it.Start), Open: float64(it.Open), High: float64(it.High), Low: float64(it.Low),
			Close: float64(it.Close), Volume: float64(it.Volume), Quote: float64(it.QuoteVolume), TradeNum: int64(it.Trades)})
	}
	if price != "" {
		banexg.ClearVolume(res)
	}
	if len(res) > n {
		if since > 0 {
			res = res[:n]
		} else {
			res = res[len(res)-n:]
		}
	}
	return res, nil
}

// depthLevel picks the smallest level count of GET /depth that covers limit (100 when unset).
func depthLevel(limit int) int {
	if limit <= 0 {
		return 100
	}
	for _, l := range depthLevels {
		if l >= limit {
			return l
		}
	}
	return depthLevels[len(depthLevels)-1]
}

func (e *Backpack) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	return e.fetchBook(market, depthLevel(limit), limit)
}

// fetchBook reads a depth snapshot of `level` rows per side and keeps `depth` rows (all when depth <= 0).
func (e *Backpack) fetchBook(market *banexg.Market, level, depth int) (*banexg.OrderBook, *errs.Error) {
	d, _, err := banexg.RequestItem[Depth](e.Exchange, "FetchOrderBook", MethodGetDepth,
		map[string]interface{}{"symbol": market.ID, "limit": strconv.Itoa(level)})
	if err != nil {
		return nil, err
	}
	asks, bids := parseLevels(d.Asks), parseLevels(d.Bids)
	if depth <= 0 {
		depth = max(len(asks), len(bids))
	}
	nonce, _ := strconv.ParseInt(string(d.LastUpdateId), 10, 64)
	return &banexg.OrderBook{
		Symbol:    market.Symbol,
		TimeStamp: d.Timestamp / 1000,
		Asks:      banexg.NewOdBookSide(false, depth, asks),
		Bids:      banexg.NewOdBookSide(true, depth, bids),
		Nonce:     nonce,
		Limit:     depth,
	}, nil
}

// parseLevels converts [price, quantity] string rows (any order) to floats.
func parseLevels(rows [][]string) [][2]float64 {
	res := make([][2]float64, 0, len(rows))
	for _, r := range rows {
		if len(r) >= 2 {
			res = append(res, [2]float64{utils.StrToFloat(r[0]), utils.StrToFloat(r[1])})
		}
	}
	return res
}

// perpMarket resolves a symbol that must be a perpetual market.
func (e *Backpack) perpMarket(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err == nil && market.Spot {
		err = errs.NewMsg(errs.CodeUnsupportMarket, "%s is a spot market, funding rates need a perpetual market", symbol)
	}
	return args, market, err
}

// fundingInterval renders the market's fundingInterval (ms) like "1h".
func fundingInterval(m *banexg.Market) string {
	ms, _ := m.Info.Map()["fundingInterval"].(float64)
	if ms <= 0 {
		return ""
	}
	return fmt.Sprintf("%dh", int64(ms/3600000))
}

func (e *Backpack) parseFundingCur(m *banexg.Market, p *MarkPrice) *banexg.FundingRateCur {
	return &banexg.FundingRateCur{
		Symbol:               m.Symbol,
		FundingRate:          float64(p.FundingRate),
		Timestamp:            e.MilliSeconds(),
		MarkPrice:            float64(p.MarkPrice),
		IndexPrice:           float64(p.IndexPrice),
		NextFundingTimestamp: int64(p.NextFundingTimestamp),
		Interval:             fundingInterval(m),
	}
}

func (e *Backpack) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, market, err := e.perpMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	marks, err := e.markPrices("FetchFundingRate", market.ID)
	if err != nil {
		return nil, err
	}
	p := marks[market.ID]
	if p == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return e.parseFundingCur(market, p), nil
}

func (e *Backpack) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	marks, err := e.markPrices("FetchFundingRates", "")
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.FundingRateCur
	for id, p := range marks {
		m := e.MarketByID(id, banexg.MarketLinear)
		if m == nil {
			continue
		}
		if _, ok := set[m.Symbol]; len(set) > 0 && !ok {
			continue
		}
		res = append(res, e.parseFundingCur(m, p))
	}
	slices.SortFunc(res, func(a, b *banexg.FundingRateCur) int { return strings.Compare(a.Symbol, b.Symbol) })
	return res, nil
}

// FetchFundingRateHistory returns settled funding rates ascending; the API lists newest first with offset paging.
func (e *Backpack) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	_, market, err := e.perpMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	// the listing leads with the running interval, whose end is in the future and whose rate is only an
	// estimate: it is not history, so it is dropped (one extra row keeps the count)
	want := limit
	if since <= 0 && want <= 0 {
		want = 100
	}
	fetch := want
	if fetch > 0 {
		fetch++
	}
	rows, err := pageHistory[FundingRate](e, "FetchFundingRateHistory", MethodGetFundingRates,
		map[string]interface{}{"symbol": market.ID}, 10000, since, fetch, func(r *FundingRate) int64 { return parseTime(r.IntervalEndTime) })
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	res := make([]*banexg.FundingRate, 0, len(rows))
	for _, r := range rows {
		if at := parseTime(r.IntervalEndTime); at <= now {
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(r.FundingRate), Timestamp: at})
		}
	}
	if want > 0 && len(res) > want {
		if since > 0 {
			res = res[:want]
		} else {
			res = res[len(res)-want:]
		}
	}
	return res, nil
}

// maxHistoryRows bounds the rows read from an offset paged history listing.
const maxHistoryRows = 10000

// pageHistory reads a newest-first, offset paged listing (pageMax rows per request) and returns it ascending by time.
// Without since it returns the newest `limit` rows (default 100); with since, the oldest `limit` rows (all when
// limit <= 0, up to maxHistoryRows) not older than since.
func pageHistory[T any](e *Backpack, caller, method string, base map[string]interface{}, pageMax int, since int64, limit int,
	tsOf func(*T) int64) ([]*T, *errs.Error) {
	want := limit
	if since <= 0 && want <= 0 {
		want = 100
	}
	size := pageMax
	if since <= 0 {
		size = min(pageMax, want)
	}
	var all []*T
	for off := 0; off < maxHistoryRows; off += size {
		args := utils.SafeParams(base)
		args["limit"], args["offset"] = size, off
		items, _, err := banexg.RequestList[T](e.Exchange, caller, method, args)
		if err != nil {
			return nil, err
		}
		reachedSince := false
		for _, it := range items {
			if since > 0 && tsOf(it) < since {
				reachedSince = true
				continue
			}
			all = append(all, it)
		}
		if reachedSince || len(items) < size || since <= 0 && len(all) >= want {
			break
		}
	}
	slices.SortStableFunc(all, func(a, b *T) int { return int(tsOf(a) - tsOf(b)) })
	if want > 0 && len(all) > want {
		if since > 0 {
			all = all[:want]
		} else {
			all = all[len(all)-want:]
		}
	}
	return all, nil
}
