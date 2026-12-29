package grvt

import (
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func makeFetchMarkets(e *Grvt) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketLinear) {
			return result, nil
		}
		raw, err := e.request(false, MethodInstruments, map[string]interface{}{"kind": []string{"PERPETUAL"}, "is_active": true})
		if err != nil {
			return nil, err
		}
		items, infos, err := utils.DecodeList[Instrument](raw)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			if m := e.parseMarket(it, infos[i]); m != nil {
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

func (e *Grvt) parseMarket(it *Instrument, info *banexg.Info) *banexg.Market {
	if it.Kind != "PERPETUAL" || it.Instrument == "" {
		return nil
	}
	fee := e.Fees.Linear
	m := &banexg.Market{
		ID: it.Instrument, LowercaseID: strings.ToLower(it.Instrument),
		Symbol: it.Base + "/" + it.Quote + ":" + it.Quote,
		Base:   it.Base, Quote: it.Quote, Settle: it.Quote, BaseID: it.Base, QuoteID: it.Quote, SettleID: it.Quote,
		Type: banexg.MarketLinear, Swap: true, Contract: true, Linear: true, ContractSize: 1,
		Active: it.Status == "ACTIVE" || it.Status == "REDUCE_ONLY",
		// create_time is not the listing: candles are served from long before it, so Created stays unknown
		Taker: fee.Taker, Maker: fee.Maker, FeeSide: fee.FeeSide,
		Precision: &banexg.Precision{
			Amount: float64(it.MinSize), ModeAmount: banexg.PrecModeTickSize,
			Price: float64(it.TickSize), ModePrice: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(it.MinSize), Max: float64(it.MaxPositionSize)},
			Cost:   banexg.LimitRange{Min: float64(it.MinNotional)},
			Market: banexg.LimitRange{},
		},
		Info: info,
	}
	if it.Status == "REDUCE_ONLY" { // positions can still be closed: Active stays true (banexg.StatusCloseOnly)
		m.Status = banexg.StatusCloseOnly
	}
	switch it.AssetClass {
	case "EQUITY":
		m.Asset = banexg.AssetStock
	case "COMMODITY":
		m.Asset = banexg.AssetCFD
	}
	return m
}

// instrumentOf is the base_decimals and hash of a loaded market.
func instrumentOf(m *banexg.Market) (hash string, decimals int) {
	hash, _ = m.Info.Map()["instrument_hash"].(string)
	d, _ := m.Info.Map()["base_decimals"].(float64)
	return hash, int(d)
}

func (e *Grvt) parseTicker(m *banexg.Market, t *Ticker, info *banexg.Info) *banexg.Ticker {
	baseVol, quoteVol := float64(t.BuyVolume24hB+t.SellVolume24hB), float64(t.BuyVolume24hQ+t.SellVolume24hQ)
	res := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: nsMs(t.EventTime), Bid: float64(t.BestBidPrice), BidVolume: float64(t.BestBidSize),
		Ask: float64(t.BestAskPrice), AskVolume: float64(t.BestAskSize), High: float64(t.HighPrice), Low: float64(t.LowPrice),
		Open: float64(t.OpenPrice), PreviousClose: float64(t.OpenPrice), Close: float64(t.LastPrice), Last: float64(t.LastPrice),
		BaseVolume: baseVol, QuoteVolume: quoteVol, MarkPrice: float64(t.MarkPrice), IndexPrice: float64(t.IndexPrice),
		OpenInterest: float64(t.OpenInterest), Info: info,
	}
	if res.Open > 0 {
		res.Change = res.Last - res.Open
		res.Percentage = res.Change / res.Open * 100
		res.Average = (res.Last + res.Open) / 2
	}
	if baseVol > 0 {
		res.Vwap = quoteVol / baseVol
	}
	return res
}

func (e *Grvt) fetchTicker(m *banexg.Market) (*Ticker, *banexg.Info, *errs.Error) {
	raw, err := e.request(false, MethodTicker, map[string]interface{}{"instrument": m.ID})
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeItem[Ticker](raw)
}

func (e *Grvt) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	t, info, err := e.fetchTicker(m)
	if err != nil {
		return nil, err
	}
	return e.parseTicker(m, t, info), nil
}

// symbolsOrAll returns the given symbols, or every active market when none are given.
func (e *Grvt) symbolsOrAll(symbols []string) ([]*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var res []*banexg.Market
	if len(symbols) == 0 {
		for _, m := range e.GetMarkets() {
			if m.Active && m.Linear {
				res = append(res, m)
			}
		}
		slices.SortFunc(res, func(a, b *banexg.Market) int { return strings.Compare(a.Symbol, b.Symbol) })
		return res, nil
	}
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		res = append(res, m)
	}
	return res, nil
}

// FetchTickers queries one ticker per symbol: GRVT has no batch ticker endpoint, so an empty symbols
// list costs one request per active market.
func (e *Grvt) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	markets, err := e.symbolsOrAll(symbols)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, 0, len(markets))
	for _, m := range markets {
		t, info, err := e.fetchTicker(m)
		if err != nil {
			return nil, err
		}
		res = append(res, e.parseTicker(m, t, info))
	}
	return res, nil
}

// bookDepth picks the smallest depth GRVT serves that covers limit.
func bookDepth(limit int) int {
	if limit <= 0 {
		return defBookDepth
	}
	for _, d := range bookDepths {
		if d >= limit {
			return d
		}
	}
	return bookDepths[len(bookDepths)-1]
}

func parseBook(symbol string, b *Book, limit int) *banexg.OrderBook {
	side := func(levels []BookLevel, isBuy bool) *banexg.OdBookSide {
		n := len(levels)
		if limit > 0 && limit < n {
			n = limit
		}
		rows := make([][2]float64, n)
		for i := 0; i < n; i++ {
			rows[i] = [2]float64{float64(levels[i].Price), float64(levels[i].Size)}
		}
		return banexg.NewOdBookSide(isBuy, max(n, 1), rows)
	}
	ts := nsMs(b.EventTime)
	return &banexg.OrderBook{
		Symbol: symbol, TimeStamp: ts, Limit: limit, Nonce: ts,
		Bids: side(b.Bids, true), Asks: side(b.Asks, false),
	}
}

func (e *Grvt) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	raw, err := e.request(false, MethodBook, map[string]interface{}{"instrument": m.ID, "depth": bookDepth(limit)})
	if err != nil {
		return nil, err
	}
	b, _, err := utils.DecodeItem[Book](raw)
	if err != nil {
		return nil, err
	}
	return parseBook(m.Symbol, b, limit), nil
}

func parseCandle(c *Candle) *banexg.Kline {
	return &banexg.Kline{
		Time: nsMs(c.OpenTime), Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low), Close: float64(c.Close),
		Volume: float64(c.VolumeB), Quote: float64(c.VolumeQ), TradeNum: c.Trades,
	}
}

// endNs is the end_time of an exclusive end: the endpoint includes candles opening exactly at end_time.
func endNs(endMs int64) string { return strconv.FormatInt(endMs*maxNs-1, 10) }

// FetchOHLCV serves candles newest first and pages backwards, so the window [since, end) is walked from
// its end. params: banexg.ParamUntil is the end time in ms.
func (e *Grvt) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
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
	kind := map[string]string{"": "TRADE", banexg.PriceTypeMark: "MARK", banexg.PriceTypeIndex: "INDEX"}[price]
	tfMs := int64(tfSecs) * 1000
	if limit <= 0 {
		limit = 500
	}
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds()
		if since > 0 {
			end = min(end, since+int64(limit)*tfMs)
		}
	}
	var res []*banexg.Kline
	for len(res) < limit {
		req := map[string]interface{}{"instrument": m.ID, "interval": interval, "type": kind,
			"end_time": endNs(end), "limit": min(limit-len(res), 1000)}
		if since > 0 {
			req["start_time"] = msNs(since)
		}
		raw, err := e.request(false, MethodKline, req)
		if err != nil {
			return nil, err
		}
		rows, _, err := utils.DecodeList[Candle](raw)
		if err != nil {
			return nil, err
		}
		oldest := end
		for _, c := range rows {
			if k := parseCandle(c); k.Time < end && (since <= 0 || k.Time >= since) {
				res = append(res, k)
				oldest = min(oldest, k.Time)
			}
		}
		if len(rows) == 0 || oldest >= end {
			break
		}
		end = oldest
	}
	slices.SortFunc(res, func(a, b *banexg.Kline) int { return int(a.Time - b.Time) })
	res = slices.CompactFunc(res, func(a, b *banexg.Kline) bool { return a.Time == b.Time })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	if price != "" {
		banexg.ClearVolume(res)
	}
	return res, nil
}

// fundingFraction converts GRVT percentage points to a fraction.
func fundingFraction(v utils.Num) float64 { return float64(v) / 100 }

func (e *Grvt) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	t, info, err := e.fetchTicker(m)
	if err != nil {
		return nil, err
	}
	return e.parseFundingCur(m, t, info), nil
}

func (e *Grvt) parseFundingCur(m *banexg.Market, t *Ticker, info *banexg.Info) *banexg.FundingRateCur {
	res := &banexg.FundingRateCur{
		Symbol: m.Symbol, FundingRate: fundingFraction(t.FundingRate), Timestamp: nsMs(t.EventTime),
		MarkPrice: float64(t.MarkPrice), IndexPrice: float64(t.IndexPrice),
		NextFundingTimestamp: nsMs(t.NextFundingTime), Info: info,
	}
	if h, _ := m.Info.Map()["funding_interval_hours"].(float64); h > 0 {
		res.Interval = utils.FmtFloat(h) + "h"
	}
	return res
}

func (e *Grvt) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	markets, err := e.symbolsOrAll(symbols)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.FundingRateCur, 0, len(markets))
	for _, m := range markets {
		t, info, err := e.fetchTicker(m)
		if err != nil {
			return nil, err
		}
		res = append(res, e.parseFundingCur(m, t, info))
	}
	return res, nil
}

// FetchFundingRateHistory returns settled funding rates ascending. The endpoint serves newest first.
func (e *Grvt) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	return banexg.FundingBackward(since, until, limit, 100, func(end int64) ([]*banexg.FundingRate, *errs.Error) {
		req := map[string]interface{}{"instrument": m.ID, "limit": 1000}
		if since > 0 {
			req["start_time"] = msNs(since)
		}
		if end > 0 {
			req["end_time"] = msNs(end)
		}
		raw, err := e.request(false, MethodFunding, req)
		if err != nil {
			return nil, err
		}
		rows, infos, err := utils.DecodeList[FundingRow](raw)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(rows))
		for i, r := range rows {
			res = append(res, &banexg.FundingRate{Symbol: m.Symbol, FundingRate: fundingFraction(r.FundingRate),
				Timestamp: nsMs(r.FundingTime), Info: infos[i]})
		}
		return res, nil
	})
}
