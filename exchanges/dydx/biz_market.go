package dydx

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const statusFinal = "FINAL_SETTLEMENT" // delisted markets stay in the Indexer forever; they are not listed

func makeFetchMarkets(e *Dydx) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketLinear) {
			return result, nil
		}
		rows, err := e.fetchPerpMarkets("")
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.item.Status == statusFinal || r.item.Ticker == "" {
				continue
			}
			m := parseMarket(r.item, r.info)
			if fee := e.Fees.Linear; fee != nil {
				m.Maker, m.Taker, m.FeeSide = fee.Maker, fee.Taker, fee.FeeSide
			}
			result[m.Symbol] = m
		}
		return result, nil
	}
}

type marketRow struct {
	item *perpMarket
	info *banexg.Info
}

// fetchPerpMarkets reads perpetualMarkets: all markets, or only the ticker.
func (e *Dydx) fetchPerpMarkets(ticker string) ([]marketRow, *errs.Error) {
	req := map[string]interface{}{}
	if ticker != "" {
		req["ticker"] = ticker
	}
	text, err := e.CallApi(MethodMarkets, MethodMarkets, req)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Markets map[string]json.RawMessage `json:"markets"`
	}
	if err = utils.UnmarshalTo([]byte(text), &rsp); err != nil {
		return nil, err
	}
	res := make([]marketRow, 0, len(rsp.Markets))
	for _, raw := range rsp.Markets {
		item, info, err := utils.DecodeItem[perpMarket](raw)
		if err != nil {
			return nil, err
		}
		res = append(res, marketRow{item, info})
	}
	return res, nil
}

func parseMarket(it *perpMarket, info *banexg.Info) *banexg.Market {
	base := strings.TrimSuffix(it.Ticker, "-USD")
	m := &banexg.Market{
		ID: it.Ticker, LowercaseID: strings.ToLower(it.Ticker),
		Symbol: base + "/" + usdc + ":" + usdc, Base: base, Quote: usdc, Settle: usdc,
		BaseID: base, QuoteID: usdc, SettleID: usdc,
		Type: banexg.MarketLinear, Swap: true, Contract: true, Linear: true, ContractSize: 1,
		Active: it.Status == "ACTIVE",
		Precision: &banexg.Precision{
			Amount: float64(it.StepSize), ModeAmount: banexg.PrecModeTickSize,
			Price: float64(it.TickSize), ModePrice: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(it.StepSize)},
			Price:    banexg.LimitRange{Min: float64(it.TickSize)},
			Leverage: banexg.LimitRange{Min: 1},
		},
		Info: info,
	}
	if imf := float64(it.InitialMarginFraction); imf > 0 {
		m.Limits.Leverage.Max = math.Floor(1/imf + 1e-9)
	}
	return m
}

// parseTicker builds a ticker from the market row. The Indexer has no ticker endpoint: the last price is the oracle
// price, bid/ask are filled only by FetchTicker (from the order book).
func parseTicker(m *banexg.Market, it *perpMarket, info *banexg.Info, now int64) *banexg.Ticker {
	oracle, change := float64(it.OraclePrice), float64(it.PriceChange24H)
	t := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: now, Close: oracle, Last: oracle, MarkPrice: oracle, IndexPrice: oracle,
		Change: change, QuoteVolume: float64(it.Volume24H), OpenInterest: float64(it.OpenInterest), Info: info,
	}
	if open := oracle - change; open > 0 {
		t.Open, t.PreviousClose = open, open
		t.Percentage = change / open * 100
		t.Average = (open + oracle) / 2
	}
	return t
}

func (e *Dydx) tickerRows(symbols []string) ([]*banexg.Ticker, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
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
	rows, err := e.fetchPerpMarkets("")
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	res := make([]*banexg.Ticker, 0, len(rows))
	for _, r := range rows {
		m := e.MarketByID(r.item.Ticker, "")
		if m != nil && (len(want) == 0 && m.Active || want[m.ID]) {
			res = append(res, parseTicker(m, r.item, r.info, now))
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Ticker) int { return strings.Compare(a.Symbol, b.Symbol) })
	return res, nil
}

// FetchTicker adds the best bid/ask (order book) and the last trade to the 24h statistics of the market.
func (e *Dydx) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, err := e.fetchPerpMarkets(m.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	t := parseTicker(m, rows[0].item, rows[0].info, e.MilliSeconds())
	var book bookResp
	if err = e.get(MethodBook, map[string]interface{}{"ticker": m.ID}, &book); err != nil {
		return nil, err
	}
	if len(book.Bids) > 0 {
		t.Bid, t.BidVolume = float64(book.Bids[0].Price), float64(book.Bids[0].Size)
	}
	if len(book.Asks) > 0 {
		t.Ask, t.AskVolume = float64(book.Asks[0].Price), float64(book.Asks[0].Size)
	}
	var tr struct {
		Trades []trade `json:"trades"`
	}
	if err = e.get(MethodTrades, map[string]interface{}{"ticker": m.ID, "limit": 1}, &tr); err != nil {
		return nil, err
	}
	if len(tr.Trades) > 0 {
		t.Last, t.Close = float64(tr.Trades[0].Price), float64(tr.Trades[0].Price)
		t.TimeStamp = utils.ParseTimeMs(tr.Trades[0].CreatedAt)
	}
	return t, nil
}

// FetchTickers returns the tickers of the symbols, or of every active market when none are given; Last is the oracle price.
func (e *Dydx) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	return e.tickerRows(symbols)
}

// bookSide builds one side of a book from levels (the side keeps the best `limit` of them).
func bookSide(levels []level, isBuy bool, limit int) *banexg.OdBookSide {
	rows := make([][2]float64, 0, len(levels))
	for _, l := range levels {
		rows = append(rows, [2]float64{float64(l.Price), float64(l.Size)})
	}
	depth := len(rows)
	if limit > 0 && limit < depth {
		depth = limit
	}
	return banexg.NewOdBookSide(isBuy, max(depth, 1), rows)
}

// FetchOrderBook reads the Indexer snapshot (about 100 levels per side, best first).
func (e *Dydx) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var b bookResp
	if err = e.get(MethodBook, map[string]interface{}{"ticker": m.ID}, &b); err != nil {
		return nil, err
	}
	return &banexg.OrderBook{
		Symbol: m.Symbol, TimeStamp: e.MilliSeconds(), Limit: limit,
		Bids: bookSide(b.Bids, true, limit), Asks: bookSide(b.Asks, false, limit),
	}, nil
}

func parseCandle(c *candle) *banexg.Kline {
	return &banexg.Kline{
		Time: utils.ParseTimeMs(c.StartedAt), Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low), Close: float64(c.Close),
		Volume: float64(c.BaseTokenVolume), Quote: float64(c.UsdVolume), TradeNum: c.Trades,
	}
}

// FetchOHLCV reads trade candles (1m 5m 15m 30m 1h 4h 1d), ascending. The Indexer serves the newest candles of a range
// first, so a window is read backwards from its end. params: banexg.ParamUntil is the end time in ms (exclusive).
func (e *Dydx) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = banexg.PopPriceType(e.Name, args); err != nil {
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
	tfMs := int64(tfSecs) * 1000
	if limit <= 0 {
		limit = 500
	}
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if since > 0 {
		span := since + int64(limit)*tfMs
		if end <= 0 || span < end {
			end = span
		}
	}
	var res []*banexg.Kline
	cursor := end // exclusive upper bound of the next page, 0 = now
	for len(res) < limit {
		req := map[string]interface{}{"ticker": m.ID, "resolution": resolution, "limit": min(limit-len(res), candleCap)}
		if cursor > 0 {
			req["toISO"] = isoOf(cursor - 1)
		}
		if since > 0 {
			req["fromISO"] = isoOf(since)
		}
		rows, _, err := getList[candle](e, MethodCandles, "candles", req)
		if err != nil {
			return nil, err
		}
		for _, c := range rows {
			res = append(res, parseCandle(c))
		}
		if len(rows) < req["limit"].(int) {
			break
		}
		cursor = res[len(res)-1].Time // rows are newest first
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
	if since > 0 {
		res = res[min(len(res), sortSearch(res, since)):]
	}
	if len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

func sortSearch(rows []*banexg.Kline, since int64) int {
	i, _ := slices.BinarySearchFunc(rows, since, func(k *banexg.Kline, t int64) int { return int(k.Time - t) })
	return i
}

func nextHour(ms int64) int64 {
	const hour = int64(time.Hour / time.Millisecond)
	return (ms/hour + 1) * hour
}

// parseFundingCur uses the funding rate predicted for the current hour (nextFundingRate), settled at the next full hour.
func parseFundingCur(m *banexg.Market, it *perpMarket, info *banexg.Info, now int64) *banexg.FundingRateCur {
	oracle := float64(it.OraclePrice)
	return &banexg.FundingRateCur{
		Symbol: m.Symbol, FundingRate: float64(it.NextFundingRate), Timestamp: now, MarkPrice: oracle, IndexPrice: oracle,
		FundingTimestamp: nextHour(now), Interval: "1h", Info: info,
	}
}

func (e *Dydx) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, err := e.fetchPerpMarkets(m.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return parseFundingCur(m, rows[0].item, rows[0].info, e.MilliSeconds()), nil
}

func (e *Dydx) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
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
	rows, err := e.fetchPerpMarkets("")
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	res := make([]*banexg.FundingRateCur, 0, len(rows))
	for _, r := range rows {
		if m := e.MarketByID(r.item.Ticker, ""); m != nil && (len(want) == 0 && m.Active || want[m.ID]) {
			res = append(res, parseFundingCur(m, r.item, r.info, now))
		}
	}
	return res, nil
}

// FetchFundingRateHistory returns the hourly settled rates ascending. Without since the latest `limit` (default 100)
// are returned. params: banexg.ParamUntil is the end time in ms (inclusive).
func (e *Dydx) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = fundingCap
	}
	cursor := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	var res []*banexg.FundingRate
	for len(res) < limit {
		req := map[string]interface{}{"ticker": m.ID, "limit": min(limit-len(res), fundingCap)}
		if cursor > 0 {
			req["effectiveBeforeOrAt"] = isoOf(cursor)
		}
		rows, infos, err := getList[fundingRow](e, MethodFunding, "historicalFunding", req)
		if err != nil {
			return nil, err
		}
		done := len(rows) < req["limit"].(int)
		for i, r := range rows {
			ts := utils.ParseTimeMs(r.EffectiveAt)
			if since > 0 && ts < since {
				done = true
				continue
			}
			res = append(res, &banexg.FundingRate{Symbol: m.Symbol, FundingRate: float64(r.Rate), Timestamp: ts, Info: infos[i]})
			cursor = ts - 1
		}
		if done {
			break
		}
	}
	slices.SortFunc(res, func(a, b *banexg.FundingRate) int { return int(a.Timestamp - b.Timestamp) })
	return res, nil
}
