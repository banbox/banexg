package kucoin

import (
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.MyTradesFetcher = (*KuCoin)(nil)

// FetchMyTrades returns account fills ascending by time: spot /hf/fills (needs a symbol, lastId paging) and
// futures /fills (symbol optional, page paging). Without since the newest `limit` fills are returned.
// Filled is the cumulative size of the order among the returned fills.
func (e *KuCoin) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, since, params)
	if err != nil {
		return nil, err
	}
	method := MethodFutGetFills
	spot := marketType == banexg.MarketSpot
	if spot {
		if market == nil {
			return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for kucoin spot FetchMyTrades")
		}
		method = MethodSpotGetFills
	}
	want := limit
	if since > 0 {
		want = 0 // read the whole range, the oldest `limit` are kept below
	}
	items, infos, err := pageItems[Fill](e, banexg.ApiFetchMyTrades, method, args, want, spot)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.MyTrade, 0, len(items))
	for i, it := range items {
		m := market
		if m == nil {
			m = e.futMarket(it.Symbol)
		}
		res = append(res, parseFill(it, infos[i], m))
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

// posSideOf is the position side of a fill of the market: futures are one-way (PosSideBoth), spot has none.
func posSideOf(market *banexg.Market) string {
	if market != nil && !market.Spot {
		return banexg.PosSideBoth
	}
	return ""
}

func parseFill(f *Fill, info *banexg.Info, market *banexg.Market) *banexg.MyTrade {
	price, ts := float64(f.Price), int64(f.CreatedAt)
	amount := float64(f.Size) * banexg.SizeMul(market)
	if f.TradeTime > 0 {
		ts = nsToMs(f.TradeTime)
	}
	cost := banexg.FillCost(market, amount, price)
	symbol, odType := f.Symbol, f.Type
	if market != nil {
		symbol = market.Symbol
	}
	if odType == "" {
		odType = f.OrderType
	}
	maker := f.Liquidity == "maker"
	var fee *banexg.Fee
	if f.Fee != 0 {
		ccy := f.FeeCurrency
		fee = &banexg.Fee{IsMaker: maker, Currency: ccy, Cost: float64(f.Fee)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: f.TradeId.String(), Symbol: symbol, Side: f.Side, Type: odType, Amount: amount, Price: price,
			Cost: cost, Order: f.OrderId, Timestamp: ts, Maker: maker, Fee: fee, Info: info},
		Average: price, PosSide: posSideOf(market), Info: info,
	}
}
