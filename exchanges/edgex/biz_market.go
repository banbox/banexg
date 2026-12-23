package edgex

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func makeFetchMarkets(e *Edgex) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketLinear) {
			return result, nil
		}
		raw, err := e.request(MethodMeta, nil)
		if err != nil {
			return nil, err
		}
		var rm struct {
			Global       Global            `json:"global"`
			CoinList     []*Coin           `json:"coinList"`
			ContractList []json.RawMessage `json:"contractList"`
		}
		if err = utils.UnmarshalTo(raw, &rm); err != nil {
			return nil, err
		}
		meta := &Meta{Global: rm.Global, CoinList: rm.CoinList}
		items, infos, err := utils.DecodeRows[Contract](rm.ContractList)
		if err != nil {
			return nil, err
		}
		meta.ContractList = items
		for i, c := range items {
			if m := e.parseMarket(meta, c, infos[i]); m != nil {
				result[m.Symbol] = m
			}
		}
		c := e.metaCache()
		c.mu.Lock()
		c.meta, c.at = meta, time.Now()
		c.mu.Unlock()
		return result, nil
	}
}

func (e *Edgex) parseMarket(meta *Meta, c *Contract, info *banexg.Info) *banexg.Market {
	base, quote := meta.coin(c.BaseCoinID), meta.coin(c.QuoteCoinID)
	if base == nil || quote == nil || c.ContractID == "" {
		return nil
	}
	fee := e.Fees.Linear
	taker, maker := utils.StrToFloat(c.DefaultTakerFeeRate), utils.StrToFloat(c.DefaultMakerFeeRate)
	if taker <= 0 {
		taker = fee.Taker
	}
	if maker <= 0 {
		maker = fee.Maker
	}
	m := &banexg.Market{
		ID: c.ContractID, LowercaseID: strings.ToLower(c.ContractID),
		Symbol: base.CoinName + "/" + quote.CoinName + ":" + quote.CoinName,
		Base:   base.CoinName, Quote: quote.CoinName, Settle: quote.CoinName,
		BaseID: c.BaseCoinID, QuoteID: c.QuoteCoinID, SettleID: c.QuoteCoinID,
		Type: banexg.MarketLinear, Swap: true, Contract: true, Linear: true, ContractSize: 1,
		Active: c.EnableTrade, Taker: taker, Maker: maker, FeeSide: fee.FeeSide,
		Precision: &banexg.Precision{
			Amount: float64(c.StepSize), ModeAmount: banexg.PrecModeTickSize,
			Price: float64(c.TickSize), ModePrice: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(c.MinOrderSize), Max: float64(c.MaxOrderSize)},
			Leverage: banexg.LimitRange{Min: 1, Max: float64(c.DisplayMaxLeverage)},
			Market:   banexg.LimitRange{},
		},
		Info: info,
	}
	switch {
	case c.IsStock:
		m.Asset = banexg.AssetStock
	case c.IsFx:
		m.Asset = banexg.AssetForex
	}
	return m
}

func (e *Edgex) parseTicker(m *banexg.Market, t *Ticker, info *banexg.Info) *banexg.Ticker {
	res := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: msOf(t.EndTime), High: float64(t.High), Low: float64(t.Low), Open: float64(t.Open), PreviousClose: float64(t.Open),
		Close: float64(t.LastPrice), Last: float64(t.LastPrice), Change: float64(t.PriceChange),
		Percentage: float64(t.PriceChangePct) * 100, BaseVolume: float64(t.Size), QuoteVolume: float64(t.Value),
		MarkPrice: float64(t.MarkPrice), IndexPrice: float64(t.IndexPrice), OpenInterest: float64(t.OpenInterest), Info: info,
	}
	if res.Open > 0 {
		res.Average = (res.Last + res.Open) / 2
	}
	if res.BaseVolume > 0 {
		res.Vwap = res.QuoteVolume / res.BaseVolume
	}
	return res
}

// fetchTicker reads the 24h ticker of one contract: the endpoint answers one contract per call and an
// empty list when contractId is omitted.
func (e *Edgex) fetchTicker(m *banexg.Market) (*Ticker, *banexg.Info, *errs.Error) {
	raw, err := e.request(MethodTicker, map[string]interface{}{"contractId": m.ID})
	if err != nil {
		return nil, nil, err
	}
	rows, infos, err := utils.DecodeList[Ticker](raw)
	if err != nil {
		return nil, nil, err
	}
	if len(rows) == 0 {
		return nil, nil, errs.NewMsg(errs.CodeDataNotFound, "edgex returned no ticker for %s", m.Symbol)
	}
	return rows[0], infos[0], nil
}

// FetchTicker returns the 24h ticker; edgeX publishes no best bid/ask in it (Bid/Ask stay 0, use the order book).
func (e *Edgex) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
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
func (e *Edgex) symbolsOrAll(symbols []string) ([]*banexg.Market, *errs.Error) {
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

// FetchTickers queries one ticker per symbol (no batch endpoint): an empty symbols list costs one request
// per active market.
func (e *Edgex) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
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

// bookLevel picks the depth the API serves (15 or 200) that covers limit.
func bookLevel(limit int) int {
	if limit > 0 && limit <= 15 {
		return 15
	}
	return maxOdBook
}

func bookRows(levels []BookLevel, n int) [][2]float64 {
	if n > 0 && n < len(levels) {
		levels = levels[:n]
	}
	rows := make([][2]float64, len(levels))
	for i, l := range levels {
		rows[i] = [2]float64{float64(l.Price), float64(l.Size)}
	}
	return rows
}

func parseBook(symbol string, d *Depth, limit int) *banexg.OrderBook {
	depth := limit
	if depth <= 0 {
		depth = d.Level
	}
	ver, _ := strconv.ParseInt(string(d.EndVersion), 10, 64)
	return &banexg.OrderBook{
		Symbol: symbol, Limit: limit, Nonce: ver,
		Bids: banexg.NewOdBookSide(true, max(depth, 1), bookRows(d.Bids, limit)),
		Asks: banexg.NewOdBookSide(false, max(depth, 1), bookRows(d.Asks, limit)),
	}
}

func (e *Edgex) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	text, err := e.CallApi(MethodDepth, MethodDepth, map[string]interface{}{"contractId": m.ID, "level": bookLevel(limit)})
	if err != nil {
		return nil, err
	}
	raw, err := envelope(text)
	if err != nil {
		return nil, err
	}
	rows, _, err := utils.DecodeList[Depth](raw)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "edgex returned no depth for %s", m.Symbol)
	}
	book := parseBook(m.Symbol, rows[0], limit)
	// the book itself carries no time; the response envelope has the venue's clock at the moment it answered
	var rsp struct {
		ResponseTime utils.Num `json:"responseTime"`
	}
	if err := utils.UnmarshalTo([]byte(text), &rsp); err == nil && rsp.ResponseTime > 0 {
		book.TimeStamp = int64(rsp.ResponseTime)
	} else {
		book.TimeStamp, book.LocalStamp = e.MilliSeconds(), true
	}
	return book, nil
}

func parseKline(k *Kline) *banexg.Kline {
	return &banexg.Kline{
		Time: msOf(k.KlineTime), Open: float64(k.Open), High: float64(k.High), Low: float64(k.Low), Close: float64(k.Close),
		Volume: float64(k.Size), Quote: float64(k.Value), TradeNum: int64(k.Trades),
	}
}

// FetchOHLCV serves last price candles. The endpoint returns newest first, so the window is bounded above:
// with since the end is since+limit candles (end exclusive). params: banexg.ParamUntil is the end time in ms.
func (e *Edgex) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	kt, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	tfSecs, terr := utils.TFToSecSafe(timeframe)
	if terr != nil || tfSecs <= 0 {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe: %s", timeframe)
	}
	if limit <= 0 {
		limit = 500
	}
	price, err := banexg.PopPriceType(e.Name, args, banexg.PriceTypeMark, banexg.PriceTypeIndex)
	if err != nil {
		return nil, err
	}
	kind := map[string]string{"": pricesLast, banexg.PriceTypeMark: "MARK_PRICE", banexg.PriceTypeIndex: "INDEX_PRICE"}[price]
	req := map[string]interface{}{"contractId": m.ID, "klineType": kt, "priceType": kind}
	if since > 0 {
		req["filterBeginKlineTimeInclusive"] = strconv.FormatInt(since, 10)
	}
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		req["filterEndKlineTimeExclusive"] = strconv.FormatInt(until, 10)
	} else if since > 0 && timeframe != "1M" {
		req["filterEndKlineTimeExclusive"] = strconv.FormatInt(since+int64(limit)*int64(tfSecs)*1000, 10)
	}
	var res []*banexg.Kline
	for len(res) < limit {
		req["size"] = min(limit-len(res), 1000)
		rows, next, err := e.pageOf(MethodKline, req)
		if err != nil {
			return nil, err
		}
		for _, raw := range rows {
			k, _, err := utils.DecodeItem[Kline](raw)
			if err != nil {
				return nil, err
			}
			res = append(res, parseKline(k))
		}
		if next == "" || next == req["offsetData"] || len(rows) == 0 {
			break
		}
		req["offsetData"] = next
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
	return res, nil
}

func (e *Edgex) parseFundingCur(m *banexg.Market, f *FundingItem, info *banexg.Info) *banexg.FundingRateCur {
	res := &banexg.FundingRateCur{
		Symbol: m.Symbol, FundingRate: float64(f.FundingRate), Timestamp: msOf(f.FundingTime),
		MarkPrice: float64(f.MarkPrice), IndexPrice: float64(f.IndexPrice), Info: info,
	}
	if mins := float64(f.IntervalMin); mins > 0 {
		res.Interval = utils.FmtFloat(mins/60) + "h"
		res.NextFundingTimestamp = res.Timestamp + int64(mins)*60000
	}
	return res
}

func (e *Edgex) fetchFunding(m *banexg.Market) (*banexg.FundingRateCur, *errs.Error) {
	raw, err := e.request(MethodFundingLast, map[string]interface{}{"contractId": m.ID})
	if err != nil {
		return nil, err
	}
	rows, infos, err := utils.DecodeList[FundingItem](raw)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "edgex returned no funding rate for %s", m.Symbol)
	}
	return e.parseFundingCur(m, rows[0], infos[0]), nil
}

// FetchFundingRate returns the latest funding rate, a fraction per funding interval (fundingRateIntervalMin).
func (e *Edgex) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	_, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	return e.fetchFunding(m)
}

func (e *Edgex) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	markets, err := e.symbolsOrAll(symbols)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.FundingRateCur, 0, len(markets))
	for _, m := range markets {
		cur, err := e.fetchFunding(m)
		if err != nil {
			return nil, err
		}
		res = append(res, cur)
	}
	return res, nil
}

// FetchFundingRateHistory returns settled funding rates ascending (the endpoint also lists the per-minute
// forecasts, filtered out here with filterSettlementFundingRate). Without since the latest limit are returned.
// The docs say the endpoint starts from the oldest row; live it serves newest first.
func (e *Edgex) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	want := banexg.FundingWant(since, limit, 100)
	req := map[string]interface{}{"contractId": m.ID, "filterSettlementFundingRate": "true"}
	if since > 0 {
		req["filterBeginTimeInclusive"] = strconv.FormatInt(since, 10)
	}
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		req["filterEndTimeExclusive"] = strconv.FormatInt(until, 10)
	}
	// pages come newest first: with since the whole window is read so that the earliest rows are kept
	var res []*banexg.FundingRate
	for pages := 0; len(res) < want || since > 0; pages++ {
		if pages == maxFundingPages {
			return nil, errs.NewMsg(errs.CodeRunTime, "funding history did not reach since=%d in %d pages, narrow the range", since, pages)
		}
		req["size"] = 100
		rows, next, err := e.pageOf(MethodFundingPage, req)
		if err != nil {
			return nil, err
		}
		for _, raw := range rows {
			f, info, err := utils.DecodeItem[FundingItem](raw)
			if err != nil {
				return nil, err
			}
			res = append(res, &banexg.FundingRate{Symbol: m.Symbol, FundingRate: float64(f.FundingRate), Timestamp: msOf(f.FundingTime), Info: info})
		}
		if next == "" || next == req["offsetData"] || len(rows) == 0 {
			break
		}
		req["offsetData"] = next
	}
	return banexg.TrimFunding(res, since, limit, 100), nil
}
