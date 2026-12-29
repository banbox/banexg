package extended

import (
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const perpType = "PERPETUAL"

func makeFetchMarkets(e *Extended) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketLinear) {
			return result, nil
		}
		items, infos, err := e.listMarkets(nil)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			if m := parseMarket(it, infos[i]); m != nil {
				if fee := e.Fees.Linear; fee != nil {
					m.Maker, m.Taker, m.FeeSide = fee.Maker, fee.Taker, fee.FeeSide
				}
				if old := result[m.Symbol]; old == nil || !old.Active {
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

// listMarkets reads the markets (all, or the named ones) with their statistics.
func (e *Extended) listMarkets(names []string) ([]*Market, []*banexg.Info, *errs.Error) {
	req := map[string]interface{}{}
	if len(names) > 0 {
		req["market"] = names
	}
	text, err := e.CallApi(MethodMarkets, MethodMarkets, req)
	if err != nil {
		return nil, nil, err
	}
	return decodeList[Market](text)
}

// parseMarket converts a perpetual market; the base asset is the market name without the collateral suffix.
// Spot markets are not loaded.
func parseMarket(it *Market, info *banexg.Info) *banexg.Market {
	if it.Type != perpType || it.Name == "" {
		return nil
	}
	quote := it.CollateralAs
	if quote == "" {
		quote = collateralAsset
	}
	base := strings.TrimSuffix(it.Name, "-"+quote)
	t := &it.Trading
	m := &banexg.Market{
		ID: it.Name, LowercaseID: strings.ToLower(it.Name), Symbol: base + "/" + quote + ":" + quote,
		Base: base, Quote: quote, Settle: quote, BaseID: it.AssetName, QuoteID: quote, SettleID: quote,
		Type: banexg.MarketLinear, Swap: true, Contract: true, Linear: true, ContractSize: 1,
		Active: it.Active && it.Status == "ACTIVE", Created: it.CreatedAt,
		Precision: &banexg.Precision{
			Amount: float64(t.MinOrderSizeChange), ModeAmount: banexg.PrecModeTickSize,
			Price: float64(t.MinPriceChange), ModePrice: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(t.MinOrderSize)},
			Cost:     banexg.LimitRange{Max: float64(t.MaxLimitOrderVal)},
			Leverage: banexg.LimitRange{Min: 1, Max: float64(t.MaxLeverage)},
			Market:   banexg.LimitRange{Max: float64(t.MaxMarketOrderVal)},
		},
		Info: info,
	}
	return m
}

func parseTicker(m *banexg.Market, it *Market, now int64, info *banexg.Info) *banexg.Ticker {
	s := &it.Stats
	last := float64(s.LastPrice)
	res := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: now, Bid: float64(s.BidPrice), Ask: float64(s.AskPrice),
		High: float64(s.DailyHigh), Low: float64(s.DailyLow), Close: last, Last: last,
		Change: float64(s.DailyPriceChange), Percentage: float64(s.DailyPriceChangePc) * 100,
		BaseVolume: float64(s.DailyVolumeBase) / 2, QuoteVolume: float64(s.DailyVolume) / 2, // both sides, see Candle.kline
		MarkPrice: float64(s.MarkPrice), IndexPrice: float64(s.IndexPrice), OpenInterest: float64(s.OpenInterestBase), Info: info,
	}
	res.Open = last - res.Change
	res.PreviousClose = res.Open
	res.Average = (last + res.Open) / 2
	return res
}

func (e *Extended) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, infos, err := e.listMarkets([]string{m.ID})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	return parseTicker(m, rows[0], e.MilliSeconds(), infos[0]), nil
}

// FetchTickers returns the tickers of the symbols, or of every active market when none are given.
func (e *Extended) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	ids, err := e.marketIDs(symbols)
	if err != nil {
		return nil, err
	}
	rows, infos, err := e.listMarkets(ids)
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	res := make([]*banexg.Ticker, 0, len(rows))
	for i, r := range rows {
		if m := e.MarketByID(r.Name, ""); m != nil && (len(symbols) > 0 || m.Active) {
			res = append(res, parseTicker(m, r, now, infos[i]))
		}
	}
	return res, nil
}

// parseBook builds a book from levels (bids descending, asks ascending).
func parseBook(symbol string, ts int64, bids, asks []bookLevel, limit int) *banexg.OrderBook {
	side := func(levels []bookLevel, isBuy bool) *banexg.OdBookSide {
		n := len(levels)
		if limit > 0 && limit < n {
			n = limit
		}
		rows := make([][2]float64, 0, n)
		for _, l := range levels[:n] {
			rows = append(rows, [2]float64{float64(l.Price), float64(l.Qty)})
		}
		return banexg.NewOdBookSide(isBuy, max(n, 1), rows)
	}
	return &banexg.OrderBook{
		Symbol: symbol, TimeStamp: ts, Limit: limit, Nonce: ts,
		Bids: side(bids, true), Asks: side(asks, false),
	}
}

// FetchOrderBook reads the snapshot (all levels, cut to limit).
func (e *Extended) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	text, err := e.CallApi(MethodBook, MethodBook, map[string]interface{}{"market": m.ID})
	if err != nil {
		return nil, err
	}
	b, _, err := decodeData[Book](text)
	if err != nil {
		return nil, err
	}
	book := parseBook(m.Symbol, e.MilliSeconds(), b.Bid, b.Ask, limit)
	book.LocalStamp = true
	return book, nil
}

// candleTypes maps the params[banexg.ParamPriceType] option to the candle type of the API.
var candleTypes = map[string]string{"": "trades", banexg.PriceTypeMark: "mark-prices", banexg.PriceTypeIndex: "index-prices"}

// kline counts each match once: the venue's candle and 24h volumes are twice the sum of its public trades.
func (c *Candle) kline() *banexg.Kline {
	return &banexg.Kline{Time: c.Time, Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low),
		Close: float64(c.Close), Volume: float64(c.Volume) / 2}
}

// FetchOHLCV reads candles. params: banexg.ParamUntil is the end time in ms (exclusive), banexg.ParamPriceType selects
// "mark" or "index" price candles (they carry no volume). Candles are served newest first, up to 2800 per request.
func (e *Extended) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	interval, err := e.TimeFrame(timeframe)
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
	candleType := candleTypes[price]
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
	var res []*banexg.Kline
	for end > since && len(res) < limit {
		text, err := e.CallApi(MethodCandles, MethodCandles, map[string]interface{}{
			"market": m.ID, "candleType": candleType, "interval": interval, "limit": min(limit-len(res), maxCandleLimit), "endTime": end - 1})
		if err != nil {
			return nil, err
		}
		rows, _, err := decodeList[Candle](text)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, c := range rows {
			if c.Time < since {
				continue
			}
			res = append(res, c.kline())
		}
		next := slices.MinFunc(rows, func(a, b *Candle) int { return int(a.Time - b.Time) }).Time
		if next >= end {
			break // the endpoint did not move backwards
		}
		end = next
	}
	sortBy(res, func(k *banexg.Kline) int64 { return k.Time })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
	if len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

const fundingInterval = "1h"

func parseFundingCur(m *banexg.Market, it *Market, now int64, info *banexg.Info) *banexg.FundingRateCur {
	s := &it.Stats
	return &banexg.FundingRateCur{
		Symbol: m.Symbol, FundingRate: float64(s.FundingRate), Timestamp: now, MarkPrice: float64(s.MarkPrice),
		IndexPrice: float64(s.IndexPrice), NextFundingTimestamp: s.NextFundingRate, Interval: fundingInterval, Info: info,
	}
}

func (e *Extended) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rows, infos, err := e.listMarkets([]string{m.ID})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return parseFundingCur(m, rows[0], e.MilliSeconds(), infos[0]), nil
}

func (e *Extended) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	ids, err := e.marketIDs(symbols)
	if err != nil {
		return nil, err
	}
	rows, infos, err := e.listMarkets(ids)
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	res := make([]*banexg.FundingRateCur, 0, len(rows))
	for i, r := range rows {
		if m := e.MarketByID(r.Name, ""); m != nil && (len(symbols) > 0 || m.Active) {
			res = append(res, parseFundingCur(m, r, now, infos[i]))
		}
	}
	return res, nil
}

// FetchFundingRateHistory returns the applied hourly rates ascending; without since the latest limit rates.
// params: banexg.ParamUntil is the end time in ms.
func (e *Extended) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	want := banexg.FundingWant(since, limit, defPageLimit)
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds()
	}
	ranged := since > 0
	if since <= 0 {
		since = end - int64(want+2)*3600*1000
	}
	base := map[string]interface{}{"market": m.ID, "startTime": since, "endTime": end}
	var res []*banexg.FundingRate
	// rows come newest first: with a start the whole range is read so that its first rows are kept
	read := want
	if ranged {
		read = banexg.FundingAll
	}
	err = e.pagedRows(MethodFunding, base, read, func(text string) (int, bool, *errs.Error) {
		rows, infos, err := decodeList[FundingRow](text)
		if err != nil {
			return 0, false, err
		}
		for i, r := range rows {
			res = append(res, &banexg.FundingRate{Symbol: m.Symbol, FundingRate: float64(r.Rate), Timestamp: r.Time, Info: infos[i]})
		}
		return len(rows), false, nil
	})
	if err != nil {
		return nil, err
	}
	if !ranged {
		since = 0
	}
	return banexg.TrimFunding(res, since, limit, defPageLimit), nil
}
