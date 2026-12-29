package pacifica

import (
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func makeFetchMarkets(e *Pacifica) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		items, infos, err := func() ([]*apiMarket, []*banexg.Info, *errs.Error) {
			env, err := e.call("FetchMarkets", MethodGetInfo, nil)
			if err != nil {
				return nil, nil, err
			}
			return utils.DecodeList[apiMarket](env.Data)
		}()
		if err != nil {
			return nil, err
		}
		result := make(banexg.MarketMap)
		for i, it := range items {
			if m := e.parseMarket(it); m != nil && slices.Contains(marketTypes, m.Type) {
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

// parseMarket builds a perpetual (BTC -> BTC/USDC:USDC, USDC margined, quantities in base units) or the spot
// market (SOL-USDC -> SOL/USDC). min_order_size / max_order_size are notional limits in USD.
func (e *Pacifica) parseMarket(it *apiMarket) *banexg.Market {
	if it.Symbol == "" {
		return nil
	}
	base := it.BaseAsset
	if base == "" {
		base = it.Symbol
	}
	m := &banexg.Market{
		ID: it.Symbol, LowercaseID: it.Symbol, Symbol: base + "/" + usdc, Base: base, Quote: usdc, BaseID: base, QuoteID: usdc,
		Type: banexg.MarketSpot, Spot: true, Active: true, Created: it.CreatedAt,
		Precision: &banexg.Precision{
			Price: float64(it.TickSize), ModePrice: banexg.PrecModeTickSize,
			Amount: float64(it.LotSize), ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(it.LotSize)},
			Price:    banexg.LimitRange{Min: float64(it.MinTick), Max: float64(it.MaxTick)},
			Cost:     banexg.LimitRange{Min: float64(it.MinOrderSize), Max: float64(it.MaxOrderSize)},
			Leverage: banexg.LimitRange{Max: float64(it.MaxLeverage)},
		},
	}
	fee := e.Fees.Main
	if it.InstrumentType != instSpot {
		m.Symbol += ":" + usdc
		m.Settle, m.SettleID = usdc, usdc
		m.Type, m.Spot = banexg.MarketLinear, false
		m.Swap, m.Contract, m.Linear = true, true, true
		m.ContractSize = 1 // quantities are in base units
		fee = e.Fees.Linear
	}
	m.Maker, m.Taker, m.FeeSide = fee.Maker, fee.Taker, fee.FeeSide
	return m
}

// fetchPrices returns GET /info/prices rows with their markets, filtered by market type and symbols.
func (e *Pacifica) fetchPrices(caller string, symbols []string, params map[string]interface{}) ([]*price, []*banexg.Market, *errs.Error) {
	args := utils.SafeParams(params)
	mt, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, nil, err
	}
	rows, _, err := getList[price](e, caller, MethodGetPrices, nil)
	if err != nil {
		return nil, nil, err
	}
	want := banexg.BuildSymbolSet(symbols)
	var prices []*price
	var markets []*banexg.Market
	for _, p := range rows {
		m := e.MarketByID(p.Symbol, "")
		if m == nil || m.Type != mt {
			continue
		}
		if _, ok := want[m.Symbol]; len(want) > 0 && !ok {
			continue
		}
		prices = append(prices, p)
		markets = append(markets, m)
	}
	return prices, markets, nil
}

func midOf(p *price) float64 {
	if p.Mid > 0 {
		return float64(p.Mid)
	}
	return float64(p.Mark)
}

// parseTicker maps a price row. There is no last trade price: Last is the mid price. Open is the oracle
// price 24 hours ago (yesterday_price) and the volume is only reported in USD, counting both sides (see candleToKline).
func parseTicker(m *banexg.Market, p *price) *banexg.Ticker {
	last, prev := midOf(p), float64(p.YesterdayPrice)
	t := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: p.Timestamp, Last: last, Close: last, Open: prev, PreviousClose: prev,
		QuoteVolume: float64(p.Volume24h) / 2, MarkPrice: float64(p.Mark), IndexPrice: float64(p.Oracle),
	}
	if prev > 0 {
		t.Change = last - prev
		t.Percentage = t.Change / prev * 100
	}
	return t
}

func (e *Pacifica) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	prices, markets, err := e.fetchPrices("FetchTickers", symbols, params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, len(prices))
	for i, p := range prices {
		res[i] = parseTicker(markets[i], p)
	}
	return res, nil
}

func (e *Pacifica) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	list, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	return list[0], nil
}

func (e *Pacifica) FetchLastPrices(symbols []string, params map[string]interface{}) ([]*banexg.LastPrice, *errs.Error) {
	prices, markets, err := e.fetchPrices("FetchLastPrices", symbols, params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.LastPrice, len(prices))
	for i, p := range prices {
		res[i] = &banexg.LastPrice{Symbol: markets[i].Symbol, Timestamp: p.Timestamp, Price: midOf(p)}
	}
	return res, nil
}

// parseBook builds an order book from the levels [bids, asks] keeping at most limit rows per side (limit <= 0: all).
func parseBook(symbol string, b *book, limit int) *banexg.OrderBook {
	side := func(levels []bookLevel, isBuy bool) *banexg.OdBookSide {
		n := len(levels)
		if limit > 0 && limit < n {
			n = limit
		}
		rows := make([][2]float64, n)
		for i := 0; i < n; i++ {
			rows[i] = [2]float64{float64(levels[i].P), float64(levels[i].A)}
		}
		return banexg.NewOdBookSide(isBuy, max(n, limit), rows)
	}
	return &banexg.OrderBook{
		Symbol: symbol, TimeStamp: b.Time, Limit: limit, Nonce: b.LI,
		Bids: side(b.Levels[0], true), Asks: side(b.Levels[1], false),
	}
}

// FetchOrderBook returns the book at aggregation level 1; the exchange serves at most 10 levels per side.
func (e *Pacifica) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	b, err := getItem[book](e, "FetchOrderBook", MethodGetBook, map[string]interface{}{"symbol": market.ID})
	if err != nil {
		return nil, err
	}
	return parseBook(market.Symbol, b, limit), nil
}

// FetchOHLCV reads /kline. since <= 0 returns the latest limit candles; params: banexg.ParamUntil is the end time in ms.
// The candle that is still forming is included.
func (e *Pacifica) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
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
	var served []string
	if !market.Spot {
		served = []string{banexg.PriceTypeMark}
	}
	price, err := banexg.PopPriceType(e.Name, args, served...)
	if err != nil {
		return nil, err
	}
	method := MethodGetKline
	if price == banexg.PriceTypeMark {
		method = MethodGetMarkKline
	}
	tfMS := int64(tfSecs) * 1000
	if limit <= 0 {
		limit = 500
	}
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds()
	}
	if since <= 0 {
		since = end - int64(limit)*tfMS
	}
	since = max(since, market.Created/tfMS*tfMS) // nothing exists before the listing
	res := make([]*banexg.Kline, 0, min(limit, maxKlines))
	sparse := false
	for cur := since; cur < end && len(res) < limit; {
		n := min(limit-len(res), maxKlines)
		if sparse {
			n = maxKlines // widen over an empty window, or a small limit crawls through it
		}
		pageEnd := min(end, cur+int64(n)*tfMS)
		rows, _, err := getList[candle](e, "FetchOHLCV", method, map[string]interface{}{
			"symbol": market.ID, "interval": interval, "start_time": cur, "end_time": pageEnd, "limit": n})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if len(res) == 0 || r.Start > res[len(res)-1].Time {
				res = append(res, candleToKline(r))
			}
		}
		cur = pageEnd
		sparse = len(rows) == 0
		if len(rows) > 0 {
			cur = max(cur, rows[len(rows)-1].Start+tfMS)
		}
	}
	if price != "" {
		banexg.ClearVolume(res)
	}
	if len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// candleToKline counts each match once: the venue's candles and 24h volume add up both the taker and the maker row of
// every trade, twice the trade stream.
func candleToKline(c *candle) *banexg.Kline {
	return &banexg.Kline{Time: c.Start, Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low),
		Close: float64(c.Close), Volume: float64(c.Volume) / 2, TradeNum: c.Trades / 2}
}

func (e *Pacifica) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	list, err := e.FetchFundingRates([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return list[0], nil
}

// FetchFundingRates returns the rate paid in the last hourly epoch (FundingRate) and the estimate for the next one.
func (e *Pacifica) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	args[banexg.ParamMarket] = banexg.MarketLinear
	prices, markets, err := e.fetchPrices("FetchFundingRates", symbols, args)
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	cur := now / hourMS * hourMS
	res := make([]*banexg.FundingRateCur, len(prices))
	for i, p := range prices {
		res[i] = &banexg.FundingRateCur{
			Symbol: markets[i].Symbol, FundingRate: float64(p.Funding), Timestamp: now, MarkPrice: float64(p.Mark),
			IndexPrice: float64(p.Oracle), FundingTimestamp: cur, NextFundingRate: float64(p.NextFunding),
			NextFundingTimestamp: cur + hourMS, Interval: "1h",
		}
	}
	return res, nil
}

// FetchFundingRateHistory pages the hourly funding history (the endpoint has no time filter). since <= 0 returns
// the latest limit rows; rows are ascending.
func (e *Pacifica) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding rates only exist for perpetual markets")
	}
	limit = banexg.FundingWant(since, limit, 100)
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	maxRows := 0
	if since <= 0 {
		maxRows = limit // newest first: the first rows are the wanted ones
	}
	rows, err := pages[fundingHist](e, "FetchFundingRateHistory", MethodGetFundingRates,
		map[string]interface{}{"symbol": market.ID, "limit": 1000}, maxRows, func(r *fundingHist) bool { return r.CreatedAt < since })
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.FundingRate, 0, len(rows))
	for _, r := range slices.Backward(rows) {
		if end > 0 && r.CreatedAt > end {
			continue
		}
		res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: float64(r.FundingRate), Timestamp: r.CreatedAt,
			Info: banexg.InfoOf(map[string]interface{}{"oracle_price": float64(r.OraclePrice), "next_funding_rate": float64(r.NextFundingRate)})})
	}
	if len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

func (e *Pacifica) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	_, err := e.LoadMarkets(reload, params)
	return err
}

// GetLeverage returns the cached leverage of the symbol (the market maximum until one was set or read) and the maximum.
func (e *Pacifica) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	_, _ = e.LoadMarkets(false, nil)
	m, err := e.GetMarket(symbol)
	if err != nil || !m.Contract {
		return 0, 0
	}
	maxLev := m.Limits.Leverage.Max
	if cur := e.CurLeverage(account, m.Symbol); cur > 0 {
		return float64(cur), maxLev
	}
	return maxLev, maxLev
}

// maintMargin is half of the initial margin at the maximum leverage (docs: Liquidations).
func maintMargin(m *banexg.Market, notional float64) float64 {
	if m.Limits.Leverage.Max <= 0 {
		return 0
	}
	return notional / (2 * m.Limits.Leverage.Max)
}

func (e *Pacifica) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	m, err := e.GetMarket(symbol)
	if err != nil {
		return 0, err
	}
	if !m.Contract {
		return 0, errs.NewMsg(errs.CodeUnsupportMarket, "maintenance margin only applies to perpetual contracts")
	}
	return maintMargin(m, cost), nil
}
