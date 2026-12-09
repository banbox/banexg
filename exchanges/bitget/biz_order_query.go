package bitget

import (
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const orderPageSize = 100

// extractList returns the item list of a response that is either a plain array or wraps it
// (mix: entrustedList, spot plan orders: orderList).
func extractList(data any) any {
	if m, ok := data.(map[string]interface{}); ok {
		for _, key := range []string{"entrustedList", "orderList", "fillList"} {
			if list, ok := m[key]; ok {
				return list
			}
		}
		return []interface{}{m} // single order detail
	}
	return data
}

// orderQuery is a resolved listing request: which endpoint, with which args, for which market type.
type orderQuery struct {
	method     string
	args       map[string]interface{}
	marketType string
}

// listOrders runs the queries and parses the orders (plan orders when algo is set).
func (e *Bitget) listOrders(queries []orderQuery, algo bool, symbol string) ([]*banexg.Order, bool, *errs.Error) {
	var result []*banexg.Order
	full := false
	for _, q := range queries {
		data, err := request[any](e, q.method, q.args)
		if err != nil {
			return nil, false, err
		}
		arr, raws, err := decodeItems[Order](extractList(data))
		if err != nil {
			return nil, false, err
		}
		full = full || len(arr) >= orderPageSize
		for i := range arr {
			order := e.parseOrder(&arr[i], raws[i], q.marketType, algo)
			if symbol == "" || order.Symbol == symbol {
				result = append(result, order)
			}
		}
	}
	return result, full, nil
}

// buildOrderQueries resolves the listing endpoints for a symbol or a market type.
// kind is "open", "history" or "fills"; algo selects the plan order endpoints.
func (e *Bitget) buildOrderQueries(symbol, kind string, since int64, limit int, args map[string]interface{}, algo bool) ([]orderQuery, *errs.Error) {
	var market *banexg.Market
	var marketType string
	var err *errs.Error
	if symbol != "" {
		if args, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, err
		}
		marketType = market.Type
		args["symbol"] = market.ID
	} else if marketType, _, err = e.LoadArgsMarketType(args); err != nil {
		return nil, err
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["endTime"] = strconv.FormatInt(until, 10)
	}
	if since > 0 {
		args["startTime"] = strconv.FormatInt(since, 10)
	}
	args["limit"] = strconv.Itoa(orderPageSize)
	if limit > 0 && limit < orderPageSize {
		args["limit"] = strconv.Itoa(limit)
	}
	if marketType == banexg.MarketSpot || marketType == banexg.MarketMargin {
		method := map[string]string{"open": MethodSpotGetUnfilled, "history": MethodSpotGetHistoryOrders, "fills": MethodSpotGetFills}[kind]
		if algo {
			method = map[string]string{"open": MethodSpotGetPlanPending, "history": MethodSpotGetPlanHistory}[kind]
		}
		return []orderQuery{{method, args, banexg.MarketSpot}}, nil
	}
	method := map[string]string{"open": MethodMixGetOrdersPending, "history": MethodMixGetOrdersHistory, "fills": MethodMixGetFills}[kind]
	planTypes := []string{""}
	if algo {
		method = map[string]string{"open": MethodMixGetPlanPending, "history": MethodMixGetPlanHistory}[kind]
		planTypes = []string{PlanNormal, PlanProfitLoss, PlanTrack}
		if pt := utils.GetMapVal(args, "planType", ""); pt != "" {
			planTypes = []string{pt}
		}
	}
	var productTypes []string
	if market != nil {
		productTypes = []string{productTypeOf(market)}
	} else {
		productTypes = e.argProductTypes(args, marketType)
	}
	var queries []orderQuery
	for _, pt := range productTypes {
		for _, planType := range planTypes {
			query := utils.SafeParams(args)
			query["productType"] = pt
			if planType != "" {
				query["planType"] = planType
			}
			queries = append(queries, orderQuery{method, query, marketTypeOfProduct(pt)})
		}
	}
	return queries, nil
}

func (e *Bitget) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	snapshot := utils.PopMapVal(args, banexg.ParamFullSnapshot, false)
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if !snapshot {
		return e.fetchOrders(symbol, "open", since, limit, args, algo)
	}
	// a full snapshot covers regular and plan orders and must prove that no page was truncated
	var result []*banexg.Order
	for _, isAlgo := range []bool{false, true} {
		queries, err := e.buildOrderQueries(symbol, "open", since, limit, utils.SafeParams(args), isAlgo)
		if err != nil {
			return nil, err
		}
		orders, full, err := e.listOrders(queries, isAlgo, symbol)
		if err != nil {
			return nil, err
		}
		if full || (limit > 0 && len(orders) >= limit) {
			return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot reached the bitget page limit: %d", orderPageSize)
		}
		result = append(result, orders...)
	}
	return result, nil
}

func (e *Bitget) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	return e.fetchOrders(symbol, "history", since, limit, args, algo)
}

func (e *Bitget) fetchOrders(symbol, kind string, since int64, limit int, args map[string]interface{}, algo bool) ([]*banexg.Order, *errs.Error) {
	queries, err := e.buildOrderQueries(symbol, kind, since, limit, args, algo)
	if err != nil {
		return nil, err
	}
	orders, _, err := e.listOrders(queries, algo, symbol)
	return orders, err
}

func (e *Bitget) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if strings.HasPrefix(id, AlgoIDPrefix) {
		algo, id = true, strings.TrimPrefix(id, AlgoIDPrefix)
	}
	if err := setOrderID(args, id); err != nil {
		return nil, err
	}
	if algo { // plan orders have no detail endpoint: look through the pending and history lists
		return e.findPlanOrder(symbol, id, utils.GetMapVal(args, "clientOid", ""), args)
	}
	args["symbol"] = market.ID
	method := MethodSpotGetOrderInfo
	if market.Contract {
		method = MethodMixGetOrderDetail
		args["productType"] = productTypeOf(market)
	}
	data, err := request[any](e, method, args)
	if err != nil {
		return nil, err
	}
	arr, raws, err := decodeItems[Order](extractList(data))
	if err != nil {
		return nil, err
	}
	if len(arr) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order not found: %s", id)
	}
	return e.parseOrder(&arr[0], raws[0], market.Type, false), nil
}

func (e *Bitget) findPlanOrder(symbol, id, clientOid string, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	for _, kind := range []string{"open", "history"} {
		query := utils.SafeParams(args)
		delete(query, "orderId")
		delete(query, "clientOid")
		orders, err := e.fetchOrders(symbol, kind, 0, 0, query, true)
		if err != nil {
			return nil, err
		}
		for _, od := range orders {
			if strings.TrimPrefix(od.ID, AlgoIDPrefix) == id || (clientOid != "" && od.ClientOrderID == clientOid) {
				return od, nil
			}
		}
	}
	return nil, errs.NewMsg(errs.CodeOrderNotFound, "plan order not found: %s", id)
}

func isYes(val string) bool {
	val = strings.ToLower(val)
	return val == "yes" || val == "true" || val == "1"
}

// hedgeSide returns the trade direction and whether it closes. Hedge mode reports the position
// direction as side; convert it back to the trade direction using tradeSide (open/close).
func hedgeSide(side, posSide, tradeSide string) (string, bool) {
	side = strings.ToLower(side)
	if posSide != banexg.PosSideLong && posSide != banexg.PosSideShort {
		return side, false
	}
	closing := strings.Contains(tradeSide, "close")
	if !closing && !strings.Contains(tradeSide, "open") {
		return side, false
	}
	if closing == (posSide == banexg.PosSideLong) {
		return banexg.OdSideSell, closing
	}
	return banexg.OdSideBuy, closing
}

// parseOrder converts REST and ws order items. Sizes are in base currency except spot market buys (quote).
func (e *Bitget) parseOrder(o *Order, info *banexg.Info, marketType string, algo bool) *banexg.Order {
	id := o.Symbol
	if id == "" {
		id = o.InstId
	}
	market := e.marketOf(id, marketType)
	symbol := id
	if market != nil {
		symbol = market.Symbol
	}
	status := o.State
	if status == "" {
		status = o.Status
	}
	if status == "" {
		status = o.PlanStatus
	}
	if mapped, ok := orderStatusMap[status]; ok {
		status = mapped
	}
	odType, tif, postOnly := banexg.OdTypeLimit, "", false
	if o.OrderType == "market" {
		odType = banexg.OdTypeMarket
	}
	switch o.Force {
	case "post_only":
		tif, postOnly = banexg.TimeInForcePO, true
	case "ioc":
		tif = banexg.TimeInForceIOC
	case "fok":
		tif = banexg.TimeInForceFOK
	case "gtc":
		tif = banexg.TimeInForceGTC
	}
	size, filled := utils.StrToFloat(o.Size), utils.StrToFloat(o.BaseVolume)
	if o.AccBaseVolume != "" { // ws: baseVolume is the latest fill, accBaseVolume the accumulated one
		filled = utils.StrToFloat(o.AccBaseVolume)
	}
	cost := utils.StrToFloat(o.QuoteVolume)
	if o.OrderType == "market" && o.Side == banexg.OdSideBuy && market != nil && market.Spot {
		cost, size = size, filled // spot market buy: size is the quote amount
	}
	price := utils.StrToFloat(o.Price)
	if price == 0 {
		price = utils.StrToFloat(o.ExecutePrice)
	}
	avg := 0.0
	if filled > 0 {
		avg = utils.StrToFloat(o.PriceAvg)
	} else if price == 0 && !algo {
		price = utils.StrToFloat(o.PriceAvg) // spot open orders report their limit price in priceAvg
	}
	remaining := 0.0
	if size > 0 {
		remaining = math.Max(size-filled, 0)
	}
	posSide := strings.ToLower(o.PosSide)
	if posSide == "net" {
		posSide = banexg.PosSideBoth
	}
	side, reduceOnly := hedgeSide(o.Side, posSide, o.TradeSide)
	reduceOnly = reduceOnly || isYes(o.ReduceOnly)
	order := &banexg.Order{
		Info: info, ID: o.OrderId, ClientOrderID: o.ClientOid, Symbol: symbol, Status: status,
		Type: odType, TimeInForce: tif, PositionSide: posSide, Side: side,
		Price: price, Average: avg, Amount: size, Filled: filled, Remaining: remaining, Cost: cost,
		Timestamp: parseInt(o.CTime), LastUpdateTimestamp: parseInt(o.UTime),
		PostOnly: postOnly, ReduceOnly: reduceOnly, Fee: parseOrderFee(o),
	}
	if filled > 0 {
		order.LastTradeTimestamp = max(order.LastUpdateTimestamp, order.Timestamp)
	}
	if algo {
		order.ID = AlgoIDPrefix + o.OrderId
		order.TriggerPrice = utils.StrToFloat(o.TriggerPrice)
		order.StopPrice = order.TriggerPrice
		switch o.PlanType {
		case PlanLoss, "pos_loss":
			order.StopLossPrice = order.TriggerPrice
		case PlanProfit, "pos_profit":
			order.TakeProfitPrice = order.TriggerPrice
		}
	}
	return order
}

// parseOrderFee reads the fee of an order: mix `fee` (+marginCoin), or feeDetail which is a list (ws)
// or a JSON text (spot REST: {"newFees":{"t":-0.1,...},"BGB":{"feeCoinCode":"BGB",...}}).
func parseOrderFee(o *Order) *banexg.Fee {
	if cost := math.Abs(utils.StrToFloat(o.Fee)); cost > 0 {
		return &banexg.Fee{Currency: o.MarginCoin, Cost: cost}
	}
	switch detail := o.FeeDetail.(type) {
	case []interface{}:
		var fee *banexg.Fee
		for _, it := range itemMaps(detail) {
			cost := math.Abs(utils.StrToFloat(getString(it, "fee")))
			if cost > 0 {
				if fee == nil {
					fee = &banexg.Fee{Currency: getString(it, "feeCoin")}
				}
				fee.Cost += cost
			}
		}
		return fee
	case string:
		var obj map[string]map[string]interface{}
		if detail == "" || utils.UnmarshalString(detail, &obj, utils.JsonNumDefault) != nil {
			return nil
		}
		fee := &banexg.Fee{}
		if nf, ok := obj["newFees"]; ok {
			if t, ok := nf["t"].(float64); ok {
				fee.Cost = math.Abs(t)
			}
		}
		for coin, item := range obj {
			if coin != "newFees" {
				fee.Currency = coin
				if code, ok := item["feeCoinCode"].(string); ok && code != "" {
					fee.Currency = code
				}
			}
		}
		if fee.Cost > 0 {
			return fee
		}
	}
	return nil
}
