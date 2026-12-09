package oanda

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.SwapRateFetcher = (*Oanda)(nil)

// fetchPrices requests pricing snapshots of instrument ids (all loaded markets when empty).
func (e *Oanda) fetchPrices(caller string, ids []string, params map[string]interface{}) ([]*ClientPrice, []*banexg.Info, *errs.Error) {
	if len(ids) == 0 {
		ids = e.IDs
	}
	args := utils.SafeParams(params)
	args["instruments"] = strings.Join(ids, ",")
	args["includeUnitsAvailable"] = false // deprecated by OANDA, only bloats the response
	var rsp struct {
		Prices []json.RawMessage `json:"prices"`
	}
	if err := e.get(caller, MethodPricing, args, &rsp); err != nil {
		return nil, nil, err
	}
	return utils.DecodeRows[ClientPrice](rsp.Prices)
}

// symbolMarkets loads markets and resolves symbols.
func (e *Oanda) symbolMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	res := make([]*banexg.Market, 0, len(symbols))
	for _, s := range symbols {
		m, err := e.GetMarket(s)
		if err != nil {
			return nil, err
		}
		res = append(res, m)
	}
	return res, nil
}

func (e *Oanda) marketIDs(symbols []string) ([]string, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(markets))
	for i, m := range markets {
		ids[i] = m.ID
	}
	return ids, nil
}

// parseTicker fills bid and ask together from the best price bucket; last/close are the mid price
// because forex has no exchange trades.
func (e *Oanda) parseTicker(p *ClientPrice, info *banexg.Info) *banexg.Ticker {
	bid, ask := float64(p.CloseoutBid), float64(p.CloseoutAsk)
	var bidVol, askVol float64
	if len(p.Bids) > 0 {
		bid, bidVol = float64(p.Bids[0].Price), float64(p.Bids[0].Liquidity)
	}
	if len(p.Asks) > 0 {
		ask, askVol = float64(p.Asks[0].Price), float64(p.Asks[0].Liquidity)
	}
	mid := (bid + ask) / 2
	return &banexg.Ticker{
		Symbol:    e.symbolOf(p.Instrument),
		TimeStamp: int64(p.Time),
		Bid:       bid, BidVolume: bidVol,
		Ask: ask, AskVolume: askVol,
		Last: mid, Close: mid, Average: mid,
		Info: info,
	}
}

func (e *Oanda) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty pricing result")
	}
	return tickers[0], nil
}

// FetchTickers returns the pricing of the symbols, or of every loaded market when none is given.
func (e *Oanda) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	ids, err := e.marketIDs(symbols)
	if err != nil {
		return nil, err
	}
	prices, infos, err := e.fetchPrices("FetchTickers", ids, params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, len(prices))
	for i, p := range prices {
		res[i] = e.parseTicker(p, infos[i])
	}
	return res, nil
}

// FetchOHLCV reads candles. params[banexg.ParamPriceType] picks the price component: mid (default), bid or ask.
// Volume is OANDA's tick count. count is capped at 5000; with `since` only, limit<=0 returns 500 candles.
// The last candle may still be forming. Daily/weekly candles follow OANDA's alignment (17:00 New York,
// Friday); params dailyAlignment, alignmentTimezone, weeklyAlignment and smooth are passed through.
func (e *Oanda) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	gran, ok := e.TimeFrames[timeframe]
	if !ok {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "oanda does not support timeframe %q", timeframe)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	pName := utils.PopMapVal(args, banexg.ParamPriceType, "mid")
	comp, ok := priceComps[pName]
	if !ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid price %q, expect mid/bid/ask", pName)
	}
	args["instrument"], args["granularity"], args["price"] = market.ID, gran, comp
	if since > 0 {
		args["from"] = fmtTime(since)
	}
	if until > 0 {
		args["to"] = fmtTime(until)
	}
	if limit > 0 && (since <= 0 || until <= 0) { // count and from+to are mutually exclusive
		args["count"] = min(limit, 5000)
	}
	var rsp struct {
		Candles []Candle `json:"candles"`
	}
	if err = e.get("FetchOHLCV", MethodCandles, args, &rsp); err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(rsp.Candles))
	for _, c := range rsp.Candles {
		d := c.Mid
		switch comp {
		case "B":
			d = c.Bid
		case "A":
			d = c.Ask
		}
		if d == nil {
			continue
		}
		res = append(res, &banexg.Kline{Time: int64(c.Time), Open: float64(d.O), High: float64(d.H),
			Low: float64(d.L), Close: float64(d.C), Volume: float64(c.Volume)})
	}
	if limit > 0 && len(res) > limit { // from+to returns the whole range
		res = res[:limit]
	}
	return res, nil
}

// bookSide converts price buckets to [price, liquidity] rows (best first).
func bookSide(buckets []PriceBucket, limit int) [][2]float64 {
	if limit > 0 && len(buckets) > limit {
		buckets = buckets[:limit]
	}
	res := make([][2]float64, len(buckets))
	for i, b := range buckets {
		res[i] = [2]float64{float64(b.Price), float64(b.Liquidity)}
	}
	return res
}

// parseBook builds an order book from the price ladder of a pricing snapshot: the liquidity buckets
// OANDA offers on each side (not a public limit order book).
func (e *Oanda) parseBook(p *ClientPrice, limit int) *banexg.OrderBook {
	asks, bids := bookSide(p.Asks, limit), bookSide(p.Bids, limit)
	return banexg.NewOrderBook(e.symbolOf(p.Instrument), int64(p.Time), int64(p.Time), asks, bids, 0, limit)
}

func (e *Oanda) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	ids, err := e.marketIDs([]string{symbol})
	if err != nil {
		return nil, err
	}
	prices, _, err := e.fetchPrices("FetchOrderBook", ids, params)
	if err != nil {
		return nil, err
	}
	if len(prices) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty pricing result")
	}
	return e.parseBook(prices[0], limit), nil
}

// FetchSwapRates returns the overnight financing rates of instruments (all when symbols is empty).
// Rates are annual decimals (0.05 = 5%) as published by OANDA; the sign is passed through unchanged
// (a negative rate is a charge). Charging days and times are in the market Info (financing).
func (e *Oanda) FetchSwapRates(symbols []string, params map[string]interface{}) ([]*banexg.SwapRate, *errs.Error) {
	var ids []string
	if len(symbols) > 0 {
		var err *errs.Error
		if ids, err = e.marketIDs(symbols); err != nil {
			return nil, err
		}
	}
	args := utils.SafeParams(params)
	if len(ids) > 0 {
		args["instruments"] = strings.Join(ids, ",")
	}
	var rsp struct {
		Instruments []json.RawMessage `json:"instruments"`
	}
	if err := e.get("FetchSwapRates", MethodInstruments, args, &rsp); err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeRows[Instrument](rsp.Instruments)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	res := make([]*banexg.SwapRate, len(items))
	for i, it := range items {
		res[i] = &banexg.SwapRate{Symbol: e.symbolOf(it.Name), Long: float64(it.Financing.LongRate),
			Short: float64(it.Financing.ShortRate), Time: now, Info: infos[i]}
	}
	return res, nil
}
