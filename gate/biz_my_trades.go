package gate

import (
	"math"
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// maxMyTrades bounds the rows read when a time range is given (listings are newest first).
const maxMyTrades = 10000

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
	want := limit
	if since > 0 || args["to"] != nil {
		want = maxMyTrades
	}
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
	items, infos, err := pageList[MyFill](e, "FetchMyTrades", method, args, want, pageArg)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.MyTrade, 0, len(items))
	for i, it := range items {
		res = append(res, parseMyFill(e, it, infos[i], marketType))
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	cums := map[string]float64{}
	for _, t := range res {
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
	}
	return res, nil
}

func parseMyFill(e *Gate, f *MyFill, info map[string]interface{}, marketType string) *banexg.MyTrade {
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
		symbol, side, feeCcy = e.symbolOf(f.CurrencyPair, marketType), f.Side, f.FeeCurrency
		amount = float64(f.Amount)
		cost = amount * price
	} else {
		market := e.marketByID(f.Contract, marketType)
		symbol, amount, side = f.Contract, math.Abs(float64(f.Size))*sizeMul(market), banexg.OdSideBuy
		if f.Size < 0 {
			side = banexg.OdSideSell
		}
		if market != nil {
			symbol, feeCcy = market.Symbol, market.Settle
			if market.Linear {
				cost = amount * price
			}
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
