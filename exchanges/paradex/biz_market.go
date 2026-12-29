package paradex

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const perpKind = "PERP"

func makeFetchMarkets(e *Paradex) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketLinear) {
			return result, nil
		}
		// without the filter the response carries every option market (14 MB)
		items, infos, err := listOf[Market](e, false, MethodMarkets, map[string]interface{}{"asset_kind": perpKind})
		if err != nil {
			return nil, err
		}
		now := e.MilliSeconds()
		for i, it := range items {
			if m := e.parseMarket(it, infos[i], now); m != nil {
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

func (e *Paradex) parseMarket(it *Market, info *banexg.Info, now int64) *banexg.Market {
	if it.AssetKind != perpKind || it.Symbol == "" {
		return nil
	}
	taker, maker := float64(it.FeeConfig.ApiFee.Taker.Fee), float64(it.FeeConfig.ApiFee.Maker.Fee)
	m := &banexg.Market{
		ID: it.Symbol, LowercaseID: strings.ToLower(it.Symbol),
		Symbol: it.BaseCurrency + "/" + it.QuoteCurrency + ":" + it.SettlementCurrency,
		Base:   it.BaseCurrency, Quote: it.QuoteCurrency, Settle: it.SettlementCurrency,
		BaseID: it.BaseCurrency, QuoteID: it.QuoteCurrency, SettleID: it.SettlementCurrency,
		Type: banexg.MarketLinear, Swap: true, Contract: true, Linear: true, ContractSize: 1,
		Active:  it.TradingMode == "STANDARD" && it.OpenAt <= now && (it.ExpiryAt == 0 || it.ExpiryAt > now),
		Created: it.OpenAt,
		Taker:   taker, Maker: maker, FeeSide: "quote",
		Precision: &banexg.Precision{
			Amount: float64(it.OrderSizeIncrement), ModeAmount: banexg.PrecModeTickSize,
			Price: float64(it.PriceTickSize), ModePrice: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(it.OrderSizeIncrement), Max: float64(it.MaxOrderSize)},
			Cost:     banexg.LimitRange{Min: float64(it.MinNotional)},
			Leverage: banexg.LimitRange{Min: 1},
		},
		Info: info,
	}
	if imf := float64(it.Delta1.ImfBase); imf > 0 {
		m.Limits.Leverage.Max = math.Round(1 / imf)
	}
	return m
}

func (e *Paradex) parseTicker(m *banexg.Market, s *Summary, info *banexg.Info) *banexg.Ticker {
	last := float64(s.LastPrice)
	res := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: s.CreatedAt, Bid: float64(s.Bid), BidVolume: float64(s.BidSize),
		Ask: float64(s.Ask), AskVolume: float64(s.AskSize), Close: last, Last: last,
		QuoteVolume: float64(s.Volume24h), MarkPrice: float64(s.MarkPrice), IndexPrice: float64(s.UnderlyingPrice),
		OpenInterest: float64(s.OpenInterest), Percentage: float64(s.PriceChangeRate) * 100, Info: info,
	}
	if res.Percentage != 0 && last > 0 {
		res.Open = last / (1 + float64(s.PriceChangeRate))
		res.PreviousClose = res.Open
		res.Change = last - res.Open
		res.Average = (last + res.Open) / 2
	}
	return res
}

func (e *Paradex) fetchSummaries(market string) ([]*Summary, []*banexg.Info, *errs.Error) {
	req := map[string]interface{}{"market": market}
	if market == "ALL" {
		req["asset_kind"] = perpKind
	}
	return listOf[Summary](e, false, MethodSummary, req)
}

func (e *Paradex) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, infos, err := e.fetchSummaries(m.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	return e.parseTicker(m, rows[0], infos[0]), nil
}

// FetchTickers returns the tickers of the symbols, or of every active market when none are given.
func (e *Paradex) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, infos, err := e.fetchSummaries("ALL")
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		want[m.ID] = true
	}
	res := make([]*banexg.Ticker, 0, len(rows))
	for i, r := range rows {
		m := e.MarketByID(r.Symbol, "")
		if m != nil && (len(want) == 0 && m.Active || want[m.ID]) {
			res = append(res, e.parseTicker(m, r, infos[i]))
		}
	}
	return res, nil
}

// parseBook builds a book from [price, size] string rows (bids descending, asks ascending).
func parseBook(symbol string, ts int64, bids, asks [][2]utils.Num, limit int) *banexg.OrderBook {
	side := func(levels [][2]utils.Num, isBuy bool) *banexg.OdBookSide {
		n := len(levels)
		if limit > 0 && limit < n {
			n = limit
		}
		rows := make([][2]float64, n)
		for i := 0; i < n; i++ {
			rows[i] = [2]float64{float64(levels[i][0]), float64(levels[i][1])}
		}
		return banexg.NewOdBookSide(isBuy, max(n, 1), rows)
	}
	return &banexg.OrderBook{
		Symbol: symbol, TimeStamp: ts, Limit: limit, Nonce: ts,
		Bids: side(bids, true), Asks: side(asks, false),
	}
}

type bookResp struct {
	Market        string         `json:"market"`
	SeqNo         int64          `json:"seq_no"`
	LastUpdatedAt int64          `json:"last_updated_at"`
	Bids          [][2]utils.Num `json:"bids"`
	Asks          [][2]utils.Num `json:"asks"`
}

// FetchOrderBook reads the snapshot; the API serves at most 100 levels per side.
func (e *Paradex) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	req := map[string]interface{}{"market": m.ID}
	if limit > 0 {
		req["depth"] = min(limit, 100)
	}
	text, err := e.CallApi(MethodBook, MethodBook, req)
	if err != nil {
		return nil, err
	}
	var b bookResp
	if err = utils.UnmarshalTo([]byte(text), &b); err != nil {
		return nil, err
	}
	ob := parseBook(m.Symbol, b.LastUpdatedAt, b.Bids, b.Asks, limit)
	ob.Nonce = b.SeqNo
	return ob, nil
}

// parseKline converts [time, open, high, low, close, volume]. The volume is in quote currency (USD, whole units).
// The open is the previous close and may lie outside [low, high] of the trades of the bar, so the range is
// widened to contain it; the base volume is estimated as quote / close.
func parseKline(row []utils.Num) *banexg.Kline {
	if len(row) < 6 {
		return nil
	}
	o, h, l, c, quote := float64(row[1]), float64(row[2]), float64(row[3]), float64(row[4]), float64(row[5])
	k := &banexg.Kline{Time: int64(row[0]), Open: o, High: max(o, h, l, c), Low: min(o, h, l, c), Close: c, Quote: quote}
	if c > 0 {
		k.Volume = quote / c
	}
	return k
}

// FetchOHLCV reads last price candles (resolutions 1,3,5,15,30,60 minutes; 4h and 1d are aggregated from the
// hourly ones). The venue omits buckets without trades; closed ones are filled in as flat zero volume bars at the
// previous close, so a quiet market yields the same continuous series as the other venues. params:
// banexg.ParamUntil is the end time in ms (exclusive).
func (e *Paradex) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	resolution, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	tfSecs, terr := utils.TFToSecSafe(timeframe)
	if terr != nil || tfSecs <= 0 {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe: %s", timeframe)
	}
	price, err := banexg.PopPriceType(e.Name, args, banexg.PriceTypeMark, banexg.PriceTypeIndex)
	if err != nil {
		return nil, err
	}
	kind := map[string]string{"": "last", banexg.PriceTypeMark: "mark", banexg.PriceTypeIndex: "underlying"}[price]
	tfMs := int64(tfSecs) * 1000
	baseMins, _ := strconv.Atoi(resolution)
	baseMs := int64(baseMins) * 60000
	if limit <= 0 {
		limit = defKlineLimit
	}
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds() + 1
		if since > 0 {
			end = min(end, since+int64(limit)*tfMs)
		}
	}
	start := since
	if start <= 0 {
		start = end - int64(limit)*tfMs
	}
	stop := end
	if tfMs > baseMs {
		// whole buckets only: the first one opening at or after start, the last one read to its end
		start = (start + tfMs - 1) / tfMs * tfMs
		stop = (end + tfMs - 1) / tfMs * tfMs
	}
	var res []*banexg.Kline
	// the endpoint caps the number of bars per request, so long ranges are read in windows
	for from := start; from < stop; from += int64(maxKlineBars) * baseMs {
		to := min(from+int64(maxKlineBars)*baseMs, stop)
		rows, err := e.fetchKlines(m.ID, resolution, kind, from, to-1)
		if err != nil {
			return nil, err
		}
		for _, k := range rows {
			if k.Time >= start && k.Time < stop {
				res = append(res, k)
			}
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
	if tfMs > baseMs {
		res = banexg.AggKlines(res, func(ms int64) int64 { return ms - ms%tfMs })
	}
	if res, err = e.fillQuietBars(m.ID, resolution, kind, res, start, end, tfMs, baseMs); err != nil {
		return nil, err
	}
	if len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	if price != "" {
		banexg.ClearVolume(res)
	}
	return res, nil
}

// klineCloseLag is how long after its end a bucket without a candle is taken to have had no trades. A candle shows a
// trade at once, and a live poller asks a couple of seconds after the close: a longer wait would deliver quiet bars
// one period late.
const klineCloseLag = int64(1000)

// fillQuietBars adds a flat bar for every closed bucket of [start, end) without trades that follows a known close:
// one of bars, else the last candle of the maxKlineBars resolution steps before start.
func (e *Paradex) fillQuietBars(market, resolution, priceKind string, bars []*banexg.Kline, start, end, tfMs, baseMs int64) ([]*banexg.Kline, *errs.Error) {
	first := (start + tfMs - 1) / tfMs * tfMs
	end = min(end, e.MilliSeconds()-klineCloseLag-tfMs+1)
	if first >= end {
		return bars, nil
	}
	prev := 0.0
	if len(bars) == 0 || bars[0].Time > first {
		rows, err := e.fetchKlines(market, resolution, priceKind, first-int64(maxKlineBars)*baseMs, first-1)
		if err != nil {
			return nil, err
		}
		last := int64(0)
		for _, k := range rows {
			if k.Time < first && k.Time >= last {
				last, prev = k.Time, k.Close
			}
		}
	}
	res := make([]*banexg.Kline, 0, len(bars))
	i := 0
	for t := first; t < end; t += tfMs {
		for ; i < len(bars) && bars[i].Time < t; i++ {
			res, prev = append(res, bars[i]), bars[i].Close
		}
		if (i >= len(bars) || bars[i].Time != t) && prev > 0 {
			res = append(res, &banexg.Kline{Time: t, Open: prev, High: prev, Low: prev, Close: prev})
		}
	}
	return append(res, bars[i:]...), nil
}

func (e *Paradex) fetchKlines(market, resolution, priceKind string, start, end int64) ([]*banexg.Kline, *errs.Error) {
	text, err := e.CallApi(MethodKlines, MethodKlines, map[string]interface{}{
		"symbol": market, "resolution": resolution, "price_kind": priceKind, "start_at": start, "end_at": end})
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Results [][]utils.Num `json:"results"`
	}
	if err = utils.UnmarshalTo([]byte(text), &rsp); err != nil {
		return nil, err
	}
	rows := make([]*banexg.Kline, 0, len(rsp.Results))
	for _, r := range rsp.Results {
		if k := parseKline(r); k != nil {
			rows = append(rows, k)
		}
	}
	return rows, nil
}

func fundingInterval(hours float64) string {
	if hours > 0 {
		return utils.FmtFloat(hours) + "h"
	}
	return ""
}

func (e *Paradex) parseFundingCur(m *banexg.Market, s *Summary, info *banexg.Info) *banexg.FundingRateCur {
	hours := s.FundingIntervalMi / 60
	if hours == 0 {
		hours, _ = m.Info.Map()["funding_period_hours"].(float64)
	}
	return &banexg.FundingRateCur{
		Symbol: m.Symbol, FundingRate: float64(s.FundingRate), Timestamp: s.CreatedAt,
		MarkPrice: float64(s.MarkPrice), IndexPrice: float64(s.UnderlyingPrice), Interval: fundingInterval(hours), Info: info,
	}
}

func (e *Paradex) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, infos, err := e.fetchSummaries(m.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return e.parseFundingCur(m, rows[0], infos[0]), nil
}

func (e *Paradex) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, infos, err := e.fetchSummaries("ALL")
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		want[m.ID] = true
	}
	res := make([]*banexg.FundingRateCur, 0, len(rows))
	for i, r := range rows {
		if m := e.MarketByID(r.Symbol, ""); m != nil && (len(want) == 0 || want[m.ID]) {
			res = append(res, e.parseFundingCur(m, r, infos[i]))
		}
	}
	return res, nil
}

// Paradex funding accrues continuously: funding/data publishes, every few seconds, the funding index (the
// cumulative USDC paid by one long unit) and the current 8h premium and rate. A position pays the growth of the
// index while it is held, so the history is reported as hourly settlements whose rate is that growth over the
// price; the settlements of any range add up to what the venue charged.
const (
	fundingSettleMs  = int64(3600 * 1000)
	fundingSettleLag = int64(10 * 1000) // a boundary is read once its samples are published
	minPricedRate    = 1e-7             // below this premium/rate does not give a usable price
)

// FetchFundingRateHistory returns the hourly funding settlements ascending: the first limit from since, or the
// latest limit (100 by default) without since. Each settlement takes one request.
func (e *Paradex) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	ctx := banexg.ContextFromParams(args)
	end := e.MilliSeconds() - fundingSettleLag
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		end = min(end, until)
	}
	end -= end % fundingSettleMs
	var at int64
	if since > 0 {
		from := max(since, m.Created)
		at = (from + fundingSettleMs - 1) / fundingSettleMs * fundingSettleMs
	} else {
		if limit <= 0 {
			limit = defPageSize
		}
		at = max(end-int64(limit-1)*fundingSettleMs, fundingSettleMs)
	}
	var res []*banexg.FundingRate
	var prev *FundingRow
	for ; at <= end && (limit <= 0 || len(res) < limit); at += fundingSettleMs {
		if cErr := ctx.Err(); cErr != nil {
			return nil, errs.New(errs.CodeRunTime, cErr)
		}
		if prev == nil {
			if prev, err = e.fundingSample(m.ID, at-fundingSettleMs); err != nil {
				return nil, err
			}
		}
		cur, err := e.fundingSample(m.ID, at)
		if err != nil {
			return nil, err
		}
		if prev != nil && cur != nil {
			res = append(res, fundingSettlement(m.Symbol, at, prev, cur))
		}
		prev = cur
	}
	return res, nil
}

// fundingSample is the last funding sample at or before at, nil when the market has none yet.
func (e *Paradex) fundingSample(market string, at int64) (*FundingRow, *errs.Error) {
	text, err := e.request(false, MethodFundingData, map[string]interface{}{"market": market, "end_at": at, "page_size": 1})
	if err != nil {
		return nil, err
	}
	var p page
	if err = utils.UnmarshalTo([]byte(text), &p); err != nil {
		return nil, err
	}
	rows, _, err := utils.DecodeList[FundingRow](p.Results)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// fundingSettlement turns the index growth between two samples into a rate of the price the venue used
// (premium / rate).
func fundingSettlement(symbol string, at int64, prev, cur *FundingRow) *banexg.FundingRate {
	price := 0.0
	for _, r := range []*FundingRow{cur, prev} {
		if rate := float64(r.FundingRate); math.Abs(rate) >= minPricedRate {
			price = float64(r.FundingPremium) / rate
			break
		}
	}
	delta := float64(cur.FundingIndex) - float64(prev.FundingIndex)
	rate := 0.0
	if price > 0 {
		rate = delta / price
	}
	return &banexg.FundingRate{Symbol: symbol, FundingRate: rate, Timestamp: at, Info: banexg.InfoOf(map[string]interface{}{
		"fundingIntervalHours": fundingSettleMs / 3600000, "fundingIndexDelta": delta,
	})}
}
