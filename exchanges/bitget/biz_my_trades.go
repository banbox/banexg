package bitget

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// fillWindowMs keeps every request inside the documented 90 day startTime-endTime limit.
const fillWindowMs = 89 * 24 * 3600 * 1000

var _ banexg.MyTradesFetcher = (*Bitget)(nil)

// FetchMyTrades returns account fills (mix/order/fills per productType, spot/trade/fills), ascending by time.
// With since the range is walked in 89 day windows up to ParamUntil (default now), each paged by idLessThan
// (newest first); without since the latest fills are returned. symbol is optional. Filled is the cumulative
// size of the order among the returned fills; State is left empty.
func (e *Bitget) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	queries, err := e.buildOrderQueries(symbol, "fills", since, limit, utils.SafeParams(params), false)
	if err != nil {
		return nil, err
	}
	var res []*banexg.MyTrade
	for _, q := range queries {
		q.args["limit"] = strconv.Itoa(orderPageSize)
		trades, err := e.fillsOfQuery(q, since, limit)
		if err != nil {
			return nil, err
		}
		res = append(res, trades...)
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

// fillsOfQuery collects the fills of one endpoint, ascending by time.
func (e *Bitget) fillsOfQuery(q orderQuery, since int64, limit int) ([]*banexg.MyTrade, *errs.Error) {
	if since <= 0 {
		return e.pageFills(q, limit)
	}
	end, _ := strconv.ParseInt(utils.GetMapVal(q.args, "endTime", ""), 10, 64)
	if end <= 0 {
		end = time.Now().UnixMilli()
	}
	var res []*banexg.MyTrade
	for start := since; start < end && (limit <= 0 || len(res) < limit); start += fillWindowMs {
		win := orderQuery{q.method, utils.SafeParams(q.args), q.marketType}
		win.args["startTime"] = strconv.FormatInt(start, 10)
		win.args["endTime"] = strconv.FormatInt(min(start+fillWindowMs, end), 10)
		part, err := e.pageFills(win, 0)
		if err != nil {
			return nil, err
		}
		res = append(res, part...)
	}
	return res, nil
}

// pageFills pages one window by idLessThan until a short page (or max fills when max > 0) and
// returns the fills ascending.
func (e *Bitget) pageFills(q orderQuery, max int) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(q.args)
	var res []*banexg.MyTrade
	for {
		data, err := request[any](e, q.method, args)
		if err != nil {
			return nil, err
		}
		arr, raws, err := decodeItems[Fill](extractList(data))
		if err != nil {
			return nil, err
		}
		for i := range arr {
			res = append(res, e.parseFill(&arr[i], raws[i], q.marketType))
		}
		if len(arr) < orderPageSize || (max > 0 && len(res) >= max) || arr[len(arr)-1].TradeId == args["idLessThan"] {
			break
		}
		args["idLessThan"] = arr[len(arr)-1].TradeId
	}
	slices.Reverse(res)
	return res, nil
}

// parseFill converts a REST fill; fee and hedge-mode side follow parseOrder.
func (e *Bitget) parseFill(f *Fill, info *banexg.Info, marketType string) *banexg.MyTrade {
	symbol := e.symbolOf(f.Symbol, marketType)
	price, amount := utils.StrToFloat(f.Price), utils.StrToFloat(f.BaseVolume)
	if price == 0 {
		price = utils.StrToFloat(f.PriceAvg)
	}
	if amount == 0 {
		amount = utils.StrToFloat(f.Size)
	}
	posSide, side := banexg.PosSideBoth, strings.ToLower(f.Side)
	if marketType != banexg.MarketSpot && (strings.Contains(f.TradeSide, "open") || strings.Contains(f.TradeSide, "close")) {
		posSide = banexg.PosSideShort
		if side == banexg.OdSideBuy {
			posSide = banexg.PosSideLong
		}
	}
	side, reduceOnly := hedgeSide(side, posSide, f.TradeSide)
	odType := ""
	if f.OrderType != "" {
		odType = banexg.OdTypeLimit
		if f.OrderType == "market" {
			odType = banexg.OdTypeMarket
		}
	}
	maker := strings.EqualFold(f.TradeScope, "maker")
	fee := parseFillFee(f.FeeDetail)
	if fee != nil {
		fee.IsMaker = maker
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: f.TradeId, Symbol: symbol, Side: side, Type: odType, Amount: amount, Price: price, Cost: price * amount,
			Order: f.OrderId, Timestamp: parseInt(f.CTime), Maker: maker, Fee: fee, Info: info,
		},
		Average: price, PosSide: posSide, ReduceOnly: reduceOnly, Info: info,
	}
}

// parseFillFee sums feeDetail: a list (mix) or a single object (spot) of {feeCoin,totalFee,...}; fees are negative.
func parseFillFee(detail any) *banexg.Fee {
	var items []map[string]interface{}
	switch d := detail.(type) {
	case map[string]interface{}:
		items = []map[string]interface{}{d}
	case []interface{}:
		items = itemMaps(d)
	}
	var fee *banexg.Fee
	for _, it := range items {
		if cost := math.Abs(utils.StrToFloat(getString(it, "totalFee"))); cost > 0 {
			if fee == nil {
				fee = &banexg.Fee{Currency: getString(it, "feeCoin")}
			}
			fee.Cost += cost
		}
	}
	return fee
}
