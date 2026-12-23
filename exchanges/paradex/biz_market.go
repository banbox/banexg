package paradex

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"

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

// FetchOHLCV reads last price candles (resolutions 1,3,5,15,30,60 minutes). Buckets without trades are
// absent. params: banexg.ParamUntil is the end time in ms (exclusive).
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
	var res []*banexg.Kline
	// the endpoint caps the number of bars per request, so long ranges are read in windows
	for from := start; from < end; from += int64(maxKlineBars) * tfMs {
		to := min(from+int64(maxKlineBars)*tfMs, end)
		rows, err := e.fetchKlines(m.ID, resolution, kind, from, to-1)
		if err != nil {
			return nil, err
		}
		for _, k := range rows {
			if k.Time >= start && k.Time < end {
				res = append(res, k)
			}
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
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

// FetchFundingRateHistory returns the funding samples ascending. The API samples every few seconds, so
// without limit only the latest 100 are returned.
func (e *Paradex) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if since > 0 {
		return e.fundingPeriods(m, since, until, limit)
	}
	if limit <= 0 {
		limit = defPageSize
	}
	base := map[string]interface{}{"market": m.ID}
	if until > 0 {
		base["end_at"] = until
	}
	var res []*banexg.FundingRate
	err = e.pagedRows(false, MethodFundingData, base, limit, func(raw json.RawMessage) (int, *errs.Error) {
		rows, infos, err := utils.DecodeList[FundingRow](raw)
		if err != nil {
			return 0, err
		}
		for i, r := range rows {
			res = append(res, &banexg.FundingRate{Symbol: m.Symbol, FundingRate: float64(r.FundingRate), Timestamp: r.CreatedAt, Info: infos[i]})
		}
		return len(rows), nil
	})
	if err != nil {
		return nil, err
	}
	return banexg.TrimFunding(res, 0, limit, defPageSize), nil
}

// fundingPeriods is the funding history from since. Paradex accrues funding continuously and publishes a sample every
// few seconds, so one row per funding period is returned: the last sample before each period boundary (UTC multiples
// of fundingPeriodMs), one request per period.
func (e *Paradex) fundingPeriods(m *banexg.Market, since, until int64, limit int) ([]*banexg.FundingRate, *errs.Error) {
	now := e.MilliSeconds()
	if until <= 0 || until > now {
		until = now
	}
	var res []*banexg.FundingRate
	// one request per period: run a batch at a time under the rate limiter, keeping the periods in order
	for end := (since/fundingPeriodMs + 1) * fundingPeriodMs; end <= until && (limit <= 0 || len(res) < limit); {
		var ends []int64
		for ; end <= until && len(ends) < fundingBatch && (limit <= 0 || len(res)+len(ends) < limit); end += fundingPeriodMs {
			ends = append(ends, end)
		}
		rows := make([]*banexg.FundingRate, len(ends))
		fails := make([]*errs.Error, len(ends))
		var wg sync.WaitGroup
		for i, at := range ends {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rows[i], fails[i] = e.fundingSample(m, max(since, at-fundingPeriodMs), at-1)
			}()
		}
		wg.Wait()
		for i, row := range rows {
			if fails[i] != nil {
				return nil, fails[i]
			}
			if row != nil {
				res = append(res, row)
			}
		}
	}
	return res, nil
}

// fundingSample is one funding sample of [start, end], nil when there is none.
func (e *Paradex) fundingSample(m *banexg.Market, start, end int64) (*banexg.FundingRate, *errs.Error) {
	text, err := e.request(false, MethodFundingData, map[string]interface{}{"market": m.ID, "page_size": 1,
		"start_at": start, "end_at": end})
	if err != nil {
		return nil, err
	}
	var p page
	if err = utils.UnmarshalTo([]byte(text), &p); err != nil {
		return nil, err
	}
	rows, infos, err := utils.DecodeList[FundingRow](p.Results)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &banexg.FundingRate{Symbol: m.Symbol, FundingRate: float64(rows[0].FundingRate),
		Timestamp: rows[0].CreatedAt, Info: infos[0]}, nil
}

const fundingBatch = 16
