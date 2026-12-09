package gate

import (
	"math"
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// maxRangeRows bounds the rows read when a time range is given (listings are newest first).
const maxRangeRows = 10000

// rangeWant is the row count a history listing must read. Listings are newest first, so a time range is read
// (up to maxRangeRows) to be able to return its oldest `limit` rows; otherwise `limit` newest rows suffice.
func rangeWant(since int64, args map[string]interface{}, limit int) int {
	if since > 0 || args["to"] != nil {
		return maxRangeRows
	}
	return limit
}

// ascLimit sorts rows ascending by time and keeps `limit` of them: the oldest ones when since is set
// (forward paging), else the newest.
func ascLimit[T any](rows []T, ts func(T) int64, limit int, since int64) []T {
	slices.SortStableFunc(rows, func(a, b T) int { return int(ts(a) - ts(b)) })
	if limit > 0 && len(rows) > limit {
		if since > 0 {
			return rows[:limit]
		}
		return rows[len(rows)-limit:]
	}
	return rows
}

var _ banexg.MyTradesFetcher = (*Gate)(nil)

// FetchMyTrades returns account fills ascending by time: spot /spot/my_trades (page paging) and futures
// /futures/{settle}/my_trades or, with since/ParamUntil, my_trades_timerange (offset paging). symbol is optional;
// futures settle follows the market type. With since up to 10000 rows of the range are read and the oldest
// `limit` returned; without since the newest `limit`. Filled is the cumulative size of the order among the
// returned fills; PosSide/ReduceOnly are not reported by Gate.
func (e *Gate) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, since, limit, params)
	if err != nil {
		return nil, err
	}
	want := rangeWant(since, args, limit)
	method, pageArg := MethodSpotGetMyTrades, "page"
	if marketType == banexg.MarketSpot {
		if err = e.spotAcct(args); err != nil {
			return nil, err
		}
		if market != nil {
			args["currency_pair"] = market.ID
		}
	} else {
		method, pageArg = MethodFutGetMyTrades, "offset"
		if args["from"] != nil || args["to"] != nil {
			method = MethodFutGetMyTradesRange
		}
		if market != nil {
			args["contract"] = market.ID
		}
	}
	items, infos, err := pageList[MyFill](e, banexg.ApiFetchMyTrades, method, args, want, pageArg)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.MyTrade, 0, len(items))
	for i, it := range items {
		res = append(res, parseMyFill(e, it, infos[i], marketType))
	}
	res = ascLimit(res, func(t *banexg.MyTrade) int64 { return t.Timestamp }, limit, since)
	cums := map[string]float64{}
	for _, t := range res {
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
	}
	return res, nil
}

func parseMyFill(e *Gate, f *MyFill, info *banexg.Info, marketType string) *banexg.MyTrade {
	id, price := f.Id.String(), float64(f.Price)
	if id == "" {
		id = f.TradeId.String()
	}
	ts := secToMs(f.CreateTime)
	if f.CreateTimeMs > 0 {
		ts = int64(f.CreateTimeMs)
	}
	var symbol, side, feeCcy string
	var amount, cost float64
	if marketType == banexg.MarketSpot {
		symbol, side, feeCcy = e.SymbolByID(f.CurrencyPair, marketType), f.Side, f.FeeCurrency
		amount = float64(f.Amount)
		cost = amount * price
	} else {
		market := e.MarketByID(f.Contract, marketType)
		symbol, amount, side = f.Contract, math.Abs(float64(f.Size))*banexg.SizeMul(market), banexg.OdSideBuy
		if f.Size < 0 {
			side = banexg.OdSideSell
		}
		if market != nil {
			symbol, feeCcy = market.Symbol, market.Settle
			cost = banexg.FillCost(market, amount, price)
		}
	}
	maker := f.Role == "maker"
	var fee *banexg.Fee
	if f.Fee != 0 {
		fee = &banexg.Fee{IsMaker: maker, Currency: feeCcy, Cost: float64(f.Fee)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: id, Symbol: symbol, Side: side, Amount: amount, Price: price, Cost: cost,
			Order: f.OrderId.String(), Timestamp: ts, Maker: maker, Fee: fee, Info: info},
		ClientID: f.Text, Average: price, Info: info,
	}
}
