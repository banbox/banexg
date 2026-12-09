package tushare

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchTicker returns the latest end-of-day quote of a stock, ETF or index: the newest daily bar with the previous
// close and change (Last equals Close, the stamp is the trade date) and, for stocks and ETFs, the day's price limits
// from stk_limit as UpperLimit/LowerLimit. Tushare has no bid/ask.
func (e *Tushare) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	spec, err := barSpecOf(market.Asset, "1d")
	if err != nil {
		return nil, err
	}
	args["ts_code"] = market.ID
	rows, err := e.fetchBack("FetchTicker", spec.method, args, tickFields, "trade_date", dayLayout, 24*time.Hour, 1)
	if err != nil {
		return nil, err
	}
	var bar Row
	for _, r := range rows {
		if bar == nil || str(r, "trade_date") > str(bar, "trade_date") {
			bar = r
		}
	}
	if bar == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no daily bar for %s", symbol)
	}
	t := &banexg.Ticker{
		Symbol: market.Symbol, TimeStamp: parseCn(dayLayout, str(bar, "trade_date")), Info: banexg.InfoOf(bar),
		Open: num(bar, "open"), High: num(bar, "high"), Low: num(bar, "low"), Close: num(bar, "close"), Last: num(bar, "close"),
		PreviousClose: num(bar, "pre_close"), Change: num(bar, "change"), Percentage: num(bar, "pct_chg"),
		BaseVolume: num(bar, "vol") * lotSize, QuoteVolume: num(bar, "amount") * 1000,
	}
	if market.Asset != banexg.AssetIndex {
		limits, err := e.query("FetchTicker", MethodStkLimit, map[string]interface{}{"ts_code": market.ID,
			"trade_date": str(bar, "trade_date")}, limitFields)
		if err != nil {
			return nil, err
		}
		if len(limits) > 0 {
			t.UpperLimit, t.LowerLimit = num(limits[0], "up_limit"), num(limits[0], "down_limit")
		}
	}
	return t, nil
}

// FetchTickers quotes the given symbols one by one; symbols are required.
func (e *Tushare) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "tushare needs the symbols to quote")
	}
	res := make([]*banexg.Ticker, 0, len(symbols))
	for _, sym := range symbols {
		t, err := e.FetchTicker(sym, utils.SafeParams(params))
		if err != nil {
			return nil, err
		}
		res = append(res, t)
	}
	return res, nil
}
