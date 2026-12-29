package lighter

import (
	"math"
	"slices"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func paramsCopy(params map[string]interface{}) map[string]interface{} {
	return utils.SafeParams(params)
}

func marketInfoInt(m *banexg.Market, key string) int {
	n, _ := m.Info.Map()[key].(int)
	return n
}

func marketIndex(m *banexg.Market) int64 {
	n, _ := strconv.ParseInt(m.ID, 10, 64)
	return n
}

func (e *Lighter) marketByID(id int64) *banexg.Market {
	return e.MarketByID(itoa(id), "")
}

func (e *Lighter) symbolOf(id int64) string {
	return e.SymbolByID(itoa(id), "")
}

func (e *Lighter) marketTypeOf(args map[string]interface{}, symbols []string) (string, *errs.Error) {
	mt, _, err := e.LoadArgsMarketType(args, symbols...)
	return mt, err
}

func makeFetchMarkets(e *Lighter) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		rsp, err := e.fetchDetails(-1)
		if err != nil {
			return nil, err
		}
		result := make(banexg.MarketMap)
		if slices.Contains(marketTypes, banexg.MarketLinear) {
			for _, m := range rsp.Perps {
				bm := e.parseMarket(m, false)
				result[bm.Symbol] = bm
			}
		}
		if slices.Contains(marketTypes, banexg.MarketSpot) {
			for _, m := range rsp.Spots {
				bm := e.parseMarket(m, true)
				result[bm.Symbol] = bm
			}
		}
		return result, nil
	}
}

// fetchDetails reads orderBookDetails (all markets when id < 0).
func (e *Lighter) fetchDetails(id int64) (*marketsRsp, *errs.Error) {
	params := map[string]interface{}{}
	if id >= 0 {
		params["market_id"] = id
	}
	raw, err := e.RequestData("FetchMarkets", MethodOrderBookDetails, params)
	if err != nil {
		return nil, err
	}
	var rsp marketsRsp
	if err = decode(raw, &rsp); err != nil {
		return nil, err
	}
	return &rsp, nil
}

func (e *Lighter) parseMarket(m *market, spot bool) *banexg.Market {
	base, quote := m.Symbol, usdc
	if spot {
		base, quote = splitPair(m.Symbol)
	}
	id := itoa(m.MarketID)
	bm := &banexg.Market{
		ID: id, LowercaseID: id, Symbol: m.Symbol, Base: base, Quote: quote, BaseID: base, QuoteID: quote,
		Active: m.Status == "active", ContractSize: 1,
		Precision: &banexg.Precision{
			Amount: float64(m.SizeDecimals), ModeAmount: banexg.PrecModeDecimalPlace,
			Price: float64(m.PriceDecimals), ModePrice: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: fnum(m.MinBaseAmount)}, Cost: banexg.LimitRange{Min: fnum(m.MinQuoteAmount)},
			Market: banexg.LimitRange{},
		},
		Info: banexg.InfoOf(map[string]interface{}{"market_id": m.MarketID, "size_decimals": m.SizeDecimals, "price_decimals": m.PriceDecimals,
			"min_imf": int(m.MinInitialMargin), "mmf": int(m.MaintMargin), "market_type": m.MarketType}),
	}
	fee := e.Fees.Main
	if spot {
		bm.Type, bm.Spot = banexg.MarketSpot, true
	} else {
		bm.Symbol = base + "/" + usdc + ":" + usdc
		bm.Settle, bm.SettleID = usdc, usdc
		bm.Type, bm.Swap, bm.Contract, bm.Linear = banexg.MarketLinear, true, true, true
		if m.MinInitialMargin > 0 {
			bm.Limits.Leverage.Max = float64(imfTick) / fnum(m.MinInitialMargin)
		}
		fee = e.Fees.Linear
	}
	bm.Taker, bm.Maker, bm.FeeSide = fee.Taker, fee.Maker, fee.FeeSide
	return bm
}

func splitPair(sym string) (string, string) {
	for i := len(sym) - 1; i > 0; i-- {
		if sym[i] == '/' {
			return sym[:i], sym[i+1:]
		}
	}
	return sym, usdc
}

func (e *Lighter) parseTicker(bm *banexg.Market, m *market, now int64) *banexg.Ticker {
	last := fnum(m.LastPrice)
	t := &banexg.Ticker{
		Symbol: bm.Symbol, TimeStamp: now, Last: last, Close: last, High: fnum(m.DailyHigh), Low: fnum(m.DailyLow),
		BaseVolume: fnum(m.DailyBaseVolume), QuoteVolume: fnum(m.DailyQuoteVolume), Percentage: fnum(m.DailyChange),
		MarkPrice: fnum(m.MarkPrice), IndexPrice: fnum(m.IndexPrice),
	}
	if t.Percentage > -100 {
		t.Open = last / (1 + t.Percentage/100)
		t.PreviousClose = t.Open
		t.Change = last - t.Open
	}
	return t
}

// FetchTickers returns 24h statistics; the endpoint carries no best bid/ask (FetchTicker adds them).
func (e *Lighter) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := paramsCopy(params)
	mt, err := e.marketTypeOf(args, symbols)
	if err != nil {
		return nil, err
	}
	rsp, err := e.fetchDetails(-1)
	if err != nil {
		return nil, err
	}
	rows := rsp.Perps
	if mt == banexg.MarketSpot {
		rows = rsp.Spots
	}
	want := banexg.BuildSymbolSet(symbols)
	now := e.MilliSeconds()
	res := make([]*banexg.Ticker, 0, len(rows))
	for _, m := range rows {
		bm := e.marketByID(m.MarketID)
		if bm == nil || bm.Type != mt {
			continue
		}
		if _, ok := want[bm.Symbol]; len(want) > 0 && !ok {
			continue
		}
		res = append(res, e.parseTicker(bm, m, now))
	}
	return res, nil
}

func (e *Lighter) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	_, bm, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rsp, err := e.fetchDetails(marketIndex(bm))
	if err != nil {
		return nil, err
	}
	rows := append(rsp.Perps, rsp.Spots...)
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	t := e.parseTicker(bm, rows[0], e.MilliSeconds())
	if book, err := e.FetchOrderBook(symbol, 1, params); err == nil && book.Bids.Depth > 0 && book.Asks.Depth > 0 {
		t.Bid, t.BidVolume = book.Bids.Price[0], book.Bids.Size[0]
		t.Ask, t.AskVolume = book.Asks.Price[0], book.Asks.Size[0]
	}
	return t, nil
}

// FetchOrderBook aggregates the resting orders (up to 250 per side) into price levels.
func (e *Lighter) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	// several orders can share a price, so always read the maximum and aggregate
	raw, err := e.RequestData("FetchOrderBook", MethodOrderBookOrders, map[string]interface{}{"market_id": market.ID, "limit": bookOrderCap})
	if err != nil {
		return nil, err
	}
	var rsp bookOrdersRsp
	if err = decode(raw, &rsp); err != nil {
		return nil, err
	}
	return &banexg.OrderBook{
		Symbol: market.Symbol, TimeStamp: e.MilliSeconds(), LocalStamp: true, Limit: limit,
		Asks: levelsOf(rsp.Asks, false, limit), Bids: levelsOf(rsp.Bids, true, limit),
	}, nil
}

// levelsOf sums orders of equal price (the API lists them best first) and keeps the best limit levels.
func levelsOf(orders []bookOrder, isBuy bool, limit int) *banexg.OdBookSide {
	rows := make([][2]float64, 0, len(orders))
	for _, o := range orders {
		if k := len(rows) - 1; k >= 0 && rows[k][0] == fnum(o.Price) {
			rows[k][1] += fnum(o.Remaining)
		} else {
			rows = append(rows, [2]float64{fnum(o.Price), fnum(o.Remaining)})
		}
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return banexg.NewOdBookSide(isBuy, len(rows), rows)
}

// FetchOHLCV pages the candles endpoint (500 per call). since<=0 returns the latest limit candles ending at
// params[ParamUntil] (default now). Zero fields are omitted by the server and decode as 0.
func (e *Lighter) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = banexg.PopPriceType(e.Name, args); err != nil {
		return nil, err
	}
	res, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	tfSecs, terr := utils.TFToSecSafe(timeframe)
	if terr != nil || tfSecs <= 0 {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe: %s", timeframe)
	}
	tfMS := int64(tfSecs) * 1000
	if limit <= 0 {
		limit = candlePageSize
	}
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds()
	}
	if since <= 0 {
		since = end - int64(limit)*tfMS
	}
	out := make([]*banexg.Kline, 0, limit)
	sparse := false
	for cur := since; cur < end && len(out) < limit; {
		span := min(limit-len(out), candlePageSize)
		if sparse {
			// an empty window (no trades, or before listing) is widened, or a small limit crawls through it
			span = candlePageSize
		}
		pageEnd := min(end, cur+int64(span)*tfMS)
		raw, err := e.RequestData("FetchOHLCV", MethodCandles, map[string]interface{}{"market_id": market.ID, "resolution": res,
			"start_timestamp": cur, "end_timestamp": pageEnd, "count_back": 0})
		if err != nil {
			return nil, err
		}
		var rsp struct {
			C []candle `json:"c"`
		}
		if err = decode(raw, &rsp); err != nil {
			return nil, err
		}
		for _, r := range rsp.C {
			if r.T >= since && (len(out) == 0 || r.T > out[len(out)-1].Time) && len(out) < limit {
				out = append(out, &banexg.Kline{Time: r.T, Open: fnum(r.O), High: fnum(r.H), Low: fnum(r.L), Close: fnum(r.C),
					Volume: fnum(r.V), Quote: fnum(r.Q)})
			}
		}
		cur = pageEnd
		sparse = len(rsp.C) == 0
		if len(rsp.C) > 0 {
			cur = max(cur, rsp.C[len(rsp.C)-1].T+tfMS)
		}
	}
	return out, nil
}

func (e *Lighter) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	list, err := e.FetchFundingRates([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return list[0], nil
}

// FetchFundingRates returns the current hourly funding rate (ratio per hour, as the funding-rates endpoint
// lists it, which also lists other venues; only exchange "lighter" rows are used).
func (e *Lighter) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	raw, err := e.RequestData("FetchFundingRates", MethodFundingRates, nil)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Rates []fundingRateRow `json:"funding_rates"`
	}
	if err = decode(raw, &rsp); err != nil {
		return nil, err
	}
	want := banexg.BuildSymbolSet(symbols)
	now := e.MilliSeconds()
	cur := now / fundingTickMs * fundingTickMs
	res := make([]*banexg.FundingRateCur, 0, len(rsp.Rates))
	for _, r := range rsp.Rates {
		m := e.marketByID(r.MarketID)
		if r.Exchange != "lighter" || m == nil || !m.Swap {
			continue
		}
		if _, ok := want[m.Symbol]; len(want) > 0 && !ok {
			continue
		}
		res = append(res, &banexg.FundingRateCur{Symbol: m.Symbol, FundingRate: fnum(r.Rate), Timestamp: now,
			FundingTimestamp: cur, NextFundingTimestamp: cur + fundingTickMs, Interval: "1h"})
	}
	return res, nil
}

// FetchFundingRateHistory returns settled hourly funding rates, oldest first. The endpoint gives the rate as an
// unsigned percentage plus the paying side; it is converted to a signed ratio (positive: longs pay).
func (e *Lighter) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	if since > 0 && until > 0 && since >= until || since >= e.MilliSeconds() {
		return []*banexg.FundingRate{}, nil // nothing has settled yet; the venue rejects an empty range
	}
	return banexg.FundingBackward(since, until, limit, 100, func(end int64) ([]*banexg.FundingRate, *errs.Error) {
		if end <= 0 {
			end = e.MilliSeconds()
		}
		// rows are hourly and the venue refuses a window without an hour boundary: ask at least two hours back
		// (rows before since are trimmed)
		start := min(max(since, end-700*fundingTickMs), end-2*fundingTickMs)
		raw, err := e.RequestData("FetchFundingRateHistory", MethodFundings, map[string]interface{}{"market_id": market.ID, "resolution": "1h",
			"start_timestamp": start, "end_timestamp": end, "count_back": 0})
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Fundings []fundingRow `json:"fundings"`
		}
		if err = decode(raw, &rsp); err != nil {
			return nil, err
		}
		res := make([]*banexg.FundingRate, 0, len(rsp.Fundings))
		for _, r := range rsp.Fundings {
			rate := fnum(r.Rate) / 100
			if r.Direction == "short" {
				rate = -rate
			}
			res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: rate, Timestamp: r.Timestamp * 1000})
		}
		return res, nil
	})
}

// LoadLeverageBrackets only loads the markets: Lighter has one margin tier per market.
func (e *Lighter) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	_, err := e.LoadMarkets(reload, params)
	return err
}

// GetLeverage returns the cached current leverage of the symbol and the market's maximum leverage.
func (e *Lighter) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	_, _ = e.LoadMarkets(false, nil)
	maxLev := 0.0
	if m, err := e.GetMarket(symbol); err == nil && m.Contract {
		maxLev = m.Limits.Leverage.Max
	}
	cur := float64(e.CurLeverage(account, symbol))
	return cur, maxLev
}

// CalcMaintMargin applies the market's maintenance margin fraction (in 1/10000) to the notional.
func (e *Lighter) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	m, err := e.GetMarket(symbol)
	if err != nil {
		return 0, err
	}
	if !m.Contract {
		return 0, errs.NewMsg(errs.CodeUnsupportMarket, "maintenance margin only applies to perpetual contracts")
	}
	return cost * float64(marketInfoInt(m, "mmf")) / imfTick, nil
}

// scaled converts a decimal amount/price to the integer wire form (value * 10^decimals).
func scaled(v float64, decimals int) int64 { return int64(math.Round(v * math.Pow10(decimals))) }
