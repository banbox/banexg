package hyperliquid

import (
	"encoding/json"
	"math"
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func makeFetchMarkets(e *Hyperliquid) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if slices.Contains(marketTypes, banexg.MarketLinear) {
			var meta perpMeta
			if err := e.info("meta", true, nil, &meta); err != nil {
				return nil, err
			}
			for _, m := range parsePerpMarkets(e, &meta) {
				result[m.Symbol] = m
			}
		}
		if slices.Contains(marketTypes, banexg.MarketSpot) {
			var meta spotMeta
			if err := e.info("spotMeta", true, nil, &meta); err != nil {
				return nil, err
			}
			for _, m := range parseSpotMarkets(e, &meta) {
				if _, ok := result[m.Symbol]; !ok {
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

func baseMarket(e *Hyperliquid, id, base, quote string, asset, szDec, maxDec int) *banexg.Market {
	return &banexg.Market{
		ID: id, LowercaseID: id, Base: base, Quote: quote, BaseID: base, QuoteID: quote,
		Active: true, ContractSize: 1,
		Precision: &banexg.Precision{
			Amount: float64(szDec), ModeAmount: banexg.PrecModeDecimalPlace,
			Price: float64(max(maxDec-szDec, 0)), ModePrice: banexg.PrecModeDecimalPlace,
		},
		Limits: &banexg.MarketLimits{
			Amount:   &banexg.LimitRange{Min: math.Pow10(-szDec)},
			Cost:     &banexg.LimitRange{Min: minOrderValue},
			Leverage: &banexg.LimitRange{}, Price: &banexg.LimitRange{}, Market: &banexg.LimitRange{},
		},
		Info: map[string]interface{}{"asset": asset, "szDecimals": szDec},
	}
}

func setFees(e *Hyperliquid, m *banexg.Market) {
	fee := e.Fees.Main
	if m.Contract {
		fee = e.Fees.Linear
	}
	m.Taker, m.Maker, m.FeeSide = fee.Taker, fee.Maker, fee.FeeSide
}

func parsePerpMarkets(e *Hyperliquid, meta *perpMeta) []*banexg.Market {
	tables := make(map[int][]marginTier, len(meta.MarginTables))
	for _, t := range meta.MarginTables {
		tables[t.ID] = t.Tiers
	}
	res := make([]*banexg.Market, 0, len(meta.Universe))
	for i, a := range meta.Universe {
		m := baseMarket(e, a.Name, a.Name, usdc, i, a.SzDecimals, maxDecimalsPerp)
		m.Symbol = a.Name + "/" + usdc + ":" + usdc
		m.Settle, m.SettleID = usdc, usdc
		m.Type, m.Swap, m.Contract, m.Linear = banexg.MarketLinear, true, true, true
		m.Active = !a.IsDelisted
		m.Limits.Leverage.Max = float64(a.MaxLeverage)
		m.Info["maxLeverage"] = a.MaxLeverage
		m.Info["onlyIsolated"] = a.OnlyIsolated || a.MarginMode == "strictIsolated" || a.MarginMode == "noCross"
		m.Info["marginTiers"] = tables[a.MarginTableID]
		if len(tables[a.MarginTableID]) == 0 {
			// older payloads: a single tier at max leverage
			m.Info["marginTiers"] = []marginTier{{LowerBound: "0", MaxLeverage: a.MaxLeverage}}
		}
		setFees(e, m)
		res = append(res, m)
	}
	return res
}

func parseSpotMarkets(e *Hyperliquid, meta *spotMeta) []*banexg.Market {
	tokens := make(map[int]spotToken, len(meta.Tokens))
	for _, t := range meta.Tokens {
		tokens[t.Index] = t
	}
	res := make([]*banexg.Market, 0, len(meta.Universe))
	for _, p := range meta.Universe {
		base, quote := tokens[p.Tokens[0]], tokens[p.Tokens[1]]
		if base.Name == "" || quote.Name == "" {
			continue
		}
		m := baseMarket(e, p.Name, base.Name, quote.Name, spotAssetBase+p.Index, base.SzDecimals, maxDecimalsSpot)
		m.Symbol = base.Name + "/" + quote.Name
		m.Type, m.Spot = banexg.MarketSpot, true
		m.Info["canonical"] = p.IsCanonical
		m.Info["tokenId"] = base.TokenID
		setFees(e, m)
		res = append(res, m)
	}
	// several tokens may share a ticker; the canonical pair (or the first listed) keeps the plain symbol
	slices.SortStableFunc(res, func(a, b *banexg.Market) int {
		ca, cb := a.Info["canonical"].(bool), b.Info["canonical"].(bool)
		if ca == cb {
			return 0
		}
		if ca {
			return -1
		}
		return 1
	})
	return res
}

// marketTypeOf resolves the market type for batch queries from params, symbols or the exchange default.
func (e *Hyperliquid) marketTypeOf(args map[string]interface{}, symbols []string) (string, *errs.Error) {
	mt, _, err := e.LoadArgsMarketType(args, symbols...)
	return mt, err
}

// assetCtxs returns the API coin names and market data of all spot or perp assets.
func (e *Hyperliquid) assetCtxs(spot bool) ([]string, []assetCtx, *errs.Error) {
	var pair [2]json.RawMessage
	typ := "metaAndAssetCtxs"
	if spot {
		typ = "spotMetaAndAssetCtxs"
	}
	if err := e.info(typ, true, nil, &pair); err != nil {
		return nil, nil, err
	}
	var ctxs []assetCtx
	if err := decode(string(pair[1]), &ctxs); err != nil {
		return nil, nil, err
	}
	coins := make([]string, len(ctxs))
	if spot {
		for i, c := range ctxs {
			coins[i] = c.Coin
		}
		return coins, ctxs, nil
	}
	var meta perpMeta
	if err := decode(string(pair[0]), &meta); err != nil {
		return nil, nil, err
	}
	for i := range coins {
		if i < len(meta.Universe) {
			coins[i] = meta.Universe[i].Name
		}
	}
	return coins, ctxs, nil
}

func (e *Hyperliquid) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	args := paramsCopy(params)
	mt, err := e.marketTypeOf(args, symbols)
	if err != nil {
		return nil, err
	}
	coins, ctxs, err := e.assetCtxs(mt == banexg.MarketSpot)
	if err != nil {
		return nil, err
	}
	want := banexg.BuildSymbolSet(symbols)
	now := e.MilliSeconds()
	res := make([]*banexg.Ticker, 0, len(ctxs))
	for i := range ctxs {
		m := e.marketByCoin(coins[i])
		if m == nil || m.Type != mt {
			continue
		}
		if _, ok := want[m.Symbol]; len(want) > 0 && !ok {
			continue
		}
		res = append(res, parseTicker(m, &ctxs[i], now))
	}
	return res, nil
}

func parseTicker(m *banexg.Market, c *assetCtx, now int64) *banexg.Ticker {
	mark, mid, prev := pf(c.MarkPx), pf(c.MidPx), pf(c.PrevDayPx)
	last := mid
	if last == 0 {
		last = mark
	}
	t := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: now, Last: last, Close: last, Open: prev, PreviousClose: prev,
		BaseVolume: pf(c.DayBaseVlm), QuoteVolume: pf(c.DayNtlVlm), MarkPrice: mark, IndexPrice: pf(c.OraclePx),
	}
	if prev > 0 {
		t.Change = last - prev
		t.Percentage = t.Change / prev * 100
	}
	return t
}

func (e *Hyperliquid) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	list, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no ticker for %s", symbol)
	}
	return list[0], nil
}

// fetchMids returns mid prices keyed by symbol for the market type (allMids is a light query).
func (e *Hyperliquid) fetchMids(marketType string) (map[string]float64, *errs.Error) {
	var mids map[string]string
	if err := e.info("allMids", false, nil, &mids); err != nil {
		return nil, err
	}
	res := make(map[string]float64, len(mids))
	for coin, px := range mids {
		if m := e.marketByCoin(coin); m != nil && m.Type == marketType {
			res[m.Symbol] = pf(px)
		}
	}
	return res, nil
}

func (e *Hyperliquid) FetchLastPrices(symbols []string, params map[string]interface{}) ([]*banexg.LastPrice, *errs.Error) {
	args := paramsCopy(params)
	mt, err := e.marketTypeOf(args, symbols)
	if err != nil {
		return nil, err
	}
	mids, err := e.fetchMids(mt)
	if err != nil {
		return nil, err
	}
	want := banexg.BuildSymbolSet(symbols)
	now := e.MilliSeconds()
	res := make([]*banexg.LastPrice, 0, len(mids))
	for sym, px := range mids {
		if _, ok := want[sym]; len(want) == 0 || ok {
			res = append(res, &banexg.LastPrice{Symbol: sym, Timestamp: now, Price: px})
		}
	}
	return res, nil
}

func (e *Hyperliquid) FetchTickerPrice(symbol string, params map[string]interface{}) (map[string]float64, *errs.Error) {
	var symbols []string
	if symbol != "" {
		symbols = []string{symbol}
	}
	list, err := e.FetchLastPrices(symbols, params)
	if err != nil {
		return nil, err
	}
	res := make(map[string]float64, len(list))
	for _, it := range list {
		res[it.Symbol] = it.Price
	}
	return res, nil
}

func (e *Hyperliquid) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var book l2Book
	if err := e.info("l2Book", false, map[string]interface{}{"coin": market.ID}, &book); err != nil {
		return nil, err
	}
	return parseBook(market.Symbol, &book, limit), nil
}

func parseBook(symbol string, b *l2Book, limit int) *banexg.OrderBook {
	side := func(levels []l2Level, isBuy bool) *banexg.OdBookSide {
		n := len(levels)
		if limit > 0 && limit < n {
			n = limit
		}
		rows := make([][2]float64, n)
		for i := 0; i < n; i++ {
			rows[i] = [2]float64{pf(levels[i].Px), pf(levels[i].Sz)}
		}
		return banexg.NewOdBookSide(isBuy, n, rows)
	}
	return &banexg.OrderBook{
		Symbol: symbol, TimeStamp: b.Time, Limit: limit, Nonce: b.Time,
		Bids: side(b.Levels[0], true), Asks: side(b.Levels[1], false),
		Cache: make([]map[string]string, 0),
	}
}

// FetchOHLCV reads candleSnapshot. The exchange only keeps the latest 5000 candles per interval.
// params: banexg.ParamUntil is the end time in ms.
func (e *Hyperliquid) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	interval := timeFrameMap[timeframe]
	tfSecs, terr := utils.TFToSecSafe(timeframe)
	if interval == "" || terr != nil || tfSecs <= 0 {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe: %s", timeframe)
	}
	tfMS := int64(tfSecs) * 1000
	if limit <= 0 {
		limit = 500
	}
	now := e.MilliSeconds()
	end := intArg(args, banexg.ParamUntil)
	if end <= 0 {
		end = now
	}
	if since <= 0 {
		since = end - int64(limit)*tfMS
	}
	// data older than the latest 5000 candles is not served
	since = max(since, now-candleCap*tfMS)
	res := make([]*banexg.Kline, 0, limit)
	for cur := since; cur < end && len(res) < limit; {
		pageEnd := min(end, cur+int64(min(limit-len(res), candleCap))*tfMS)
		var rows []candle
		req := map[string]interface{}{"coin": market.ID, "interval": interval, "startTime": cur, "endTime": pageEnd}
		if err := e.info("candleSnapshot", true, map[string]interface{}{"req": req}, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			if len(res) == 0 || r.T > res[len(res)-1].Time {
				res = append(res, &banexg.Kline{Time: r.T, Open: pf(r.O), High: pf(r.H), Low: pf(r.L),
					Close: pf(r.C), Volume: pf(r.V), TradeNum: r.N})
			}
		}
		cur = pageEnd
		if len(rows) > 0 {
			cur = max(cur, rows[len(rows)-1].T+tfMS)
		}
	}
	return res, nil
}

func intArg(args map[string]interface{}, key string) int64 {
	switch v := args[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

func (e *Hyperliquid) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	list, err := e.FetchFundingRates([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", symbol)
	}
	return list[0], nil
}

const hourMS = int64(3600 * 1000)

// FetchFundingRates returns the current hourly funding rate. Hyperliquid settles funding every hour at
// the rate accrued over that hour, so the next rate is reported as the same value.
func (e *Hyperliquid) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	coins, ctxs, err := e.assetCtxs(false)
	if err != nil {
		return nil, err
	}
	want := banexg.BuildSymbolSet(symbols)
	now := e.MilliSeconds()
	cur := now / hourMS * hourMS
	res := make([]*banexg.FundingRateCur, 0, len(ctxs))
	for i, c := range ctxs {
		m := e.marketByCoin(coins[i])
		if m == nil || !m.Swap {
			continue
		}
		if _, ok := want[m.Symbol]; len(want) > 0 && !ok {
			continue
		}
		rate := pf(c.Funding)
		res = append(res, &banexg.FundingRateCur{
			Symbol: m.Symbol, FundingRate: rate, Timestamp: now, MarkPrice: pf(c.MarkPx), IndexPrice: pf(c.OraclePx),
			FundingTimestamp: cur, NextFundingRate: rate, NextFundingTimestamp: cur + hourMS, Interval: "1h",
		})
	}
	return res, nil
}

// FetchFundingRateHistory pages fundingHistory (500 rows per call, oldest first).
func (e *Hyperliquid) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	end := intArg(args, banexg.ParamUntil)
	if since <= 0 {
		since = e.MilliSeconds() - int64(limit)*hourMS
	}
	res := make([]*banexg.FundingRate, 0, limit)
	for cur := since; len(res) < limit; {
		req := map[string]interface{}{"coin": market.ID, "startTime": cur}
		if end > 0 {
			req["endTime"] = end
		}
		var rows []struct {
			Coin        string `json:"coin"`
			FundingRate string `json:"fundingRate"`
			Premium     string `json:"premium"`
			Time        int64  `json:"time"`
		}
		if err := e.info("fundingHistory", true, req, &rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			if len(res) < limit {
				res = append(res, &banexg.FundingRate{Symbol: market.Symbol, FundingRate: pf(r.FundingRate), Timestamp: r.Time,
					Info: map[string]interface{}{"premium": r.Premium}})
			}
		}
		if len(rows) < fundingPageCap {
			break
		}
		cur = rows[len(rows)-1].Time + 1
	}
	return res, nil
}

// brackets derives leverage brackets from the margin table of the market: the maintenance margin
// rate of a tier is 1/(2*maxLeverage), with a deduction that keeps the margin continuous across tiers.
func brackets(m *banexg.Market) *banexg.SymbolLvgBrackets {
	tiers, _ := m.Info["marginTiers"].([]marginTier)
	res := &banexg.SymbolLvgBrackets{Symbol: m.Symbol}
	cum, prevRate := 0.0, 0.0
	for i, t := range tiers {
		floor := pf(t.LowerBound)
		rate := 1 / (2 * float64(t.MaxLeverage))
		if i > 0 {
			cum += floor * (rate - prevRate)
		}
		b := &banexg.LvgBracket{
			BaseLvgBracket: banexg.BaseLvgBracket{Bracket: i + 1, InitialLeverage: t.MaxLeverage, MaintMarginRatio: rate, Cum: cum},
			Floor:          floor,
		}
		if i+1 < len(tiers) {
			b.Capacity = pf(tiers[i+1].LowerBound)
		}
		res.Brackets = append(res.Brackets, b)
		prevRate = rate
	}
	return res
}

func (e *Hyperliquid) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	_, err := e.LoadMarkets(reload, params)
	return err
}

func (e *Hyperliquid) InitLeverageBrackets() *errs.Error { return nil }

// GetLeverage returns the cached current leverage and the max leverage allowed at the notional.
func (e *Hyperliquid) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	_, _ = e.LoadMarkets(false, nil)
	maxLev := 0.0
	if m, err := e.GetMarket(symbol); err == nil && m.Contract {
		for _, b := range brackets(m).Brackets {
			if notional < b.Floor {
				break
			}
			maxLev = float64(b.InitialLeverage)
		}
	}
	if account == "" {
		account = e.DefAccName
	}
	cur := 0.0
	if acc, ok := e.Accounts[account]; ok && acc.LockLeverage != nil {
		acc.LockLeverage.Lock()
		cur = float64(acc.Leverages[symbol])
		acc.LockLeverage.Unlock()
	}
	return cur, maxLev
}

func (e *Hyperliquid) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	m, err := e.GetMarket(symbol)
	if err != nil {
		return 0, err
	}
	if !m.Contract {
		return 0, errs.NewMsg(errs.CodeUnsupportMarket, "maintenance margin only applies to perpetual contracts")
	}
	return maintMargin(m, cost), nil
}

func maintMargin(m *banexg.Market, notional float64) float64 {
	var margin float64
	for _, b := range brackets(m).Brackets {
		if notional < b.Floor {
			break
		}
		margin = b.MaintMarginRatio*notional - b.Cum
	}
	return margin
}

func paramsCopy(params map[string]interface{}) map[string]interface{} {
	res := make(map[string]interface{}, len(params))
	for k, v := range params {
		res[k] = v
	}
	return res
}
