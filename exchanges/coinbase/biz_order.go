package coinbase

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// orderConfig builds Coinbase's order_configuration for the order type and options. Market buys are sized in base
// unless cost (quote amount) is given. A stop trigger (stopLossPrice/triggerPrice or takeProfitPrice) makes a
// stop-limit order whose limit is price.
func (e *Coinbase) orderConfig(market *banexg.Market, odType, side string, amount, price float64, o *banexg.OrderOpts) (map[string]interface{}, *errs.Error) {
	tif, postOnly, cost := o.TimeInForce, o.PostOnly, o.Cost
	switch odType {
	case banexg.OdTypeMarket, banexg.OdTypeLimit, banexg.OdTypeStopLimit, banexg.OdTypeTakeProfitLimit:
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "coinbase does not support order type %s", odType)
	}
	trig, isTP, terr := o.OneTrigger(odType)
	if terr != nil {
		return nil, terr
	}
	if odType == banexg.OdTypeMarket && trig > 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "coinbase has no stop market orders")
	}
	switch tif {
	case "", banexg.TimeInForceGTC, banexg.TimeInForceIOC, banexg.TimeInForceFOK, banexg.TimeInForceGTD:
	default:
		return nil, errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce for coinbase: %s", tif)
	}
	endTime := ""
	if o.GoodTillDate > 0 {
		if tif != banexg.TimeInForceGTD {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs timeInForce GTD", banexg.ParamGoodTillDate)
		}
		endTime = msToRFC3339(o.GoodTillDate)
	} else if tif == banexg.TimeInForceGTD {
		return nil, errs.NewMsg(errs.CodeParamRequired, "GTD orders need params %s", banexg.ParamGoodTillDate)
	}
	strs := func(kv ...string) map[string]interface{} {
		res := map[string]interface{}{}
		for i := 0; i+1 < len(kv); i += 2 {
			res[kv[i]] = kv[i+1]
		}
		return res
	}
	base, err := e.PrecAmount(market, amount)
	quoteSized := odType == banexg.OdTypeMarket && cost > 0
	if err != nil && !quoteSized {
		return nil, err
	}
	baseStr := utils.FmtFloat(base)
	if odType == banexg.OdTypeMarket {
		if postOnly {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		key := cfgMarketIoc
		if tif == banexg.TimeInForceFOK {
			key = cfgMarketFok
		}
		if quoteSized {
			c, err := e.PrecCost(market, cost)
			return map[string]interface{}{key: strs("quote_size", utils.FmtFloat(c))}, err
		}
		return map[string]interface{}{key: strs("base_size", baseStr)}, nil
	}
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price is required for %s orders", odType)
	}
	p, err := e.PrecPrice(market, price)
	if err != nil {
		return nil, err
	}
	limit := utils.FmtFloat(p)
	if trig > 0 {
		sp, err := e.PrecPrice(market, trig)
		if err != nil {
			return nil, err
		}
		dir := stopDirUp // buy stops and sell take-profits trigger when the price rises
		if (side == banexg.OdSideSell) != isTP {
			dir = stopDirDown
		}
		if o.TriggerDirection != "" {
			dir = map[string]string{banexg.TriggerUp: stopDirUp, banexg.TriggerDown: stopDirDown}[o.TriggerDirection]
		}
		stopCfg := strs("base_size", baseStr, "limit_price", limit, "stop_price", utils.FmtFloat(sp), "stop_direction", dir)
		switch {
		case postOnly:
			return nil, errs.NewMsg(errs.CodeNotSupport, "stop-limit orders cannot be postOnly")
		case tif == banexg.TimeInForceGTD:
			stopCfg["end_time"] = endTime
			return map[string]interface{}{cfgStopLimGtd: stopCfg}, nil
		case tif != "" && tif != banexg.TimeInForceGTC:
			// stop-limit orders exist as GTC and GTD only; never silently place a different kind of order
			return nil, errs.NewMsg(errs.CodeParamInvalid, "stop-limit orders support GTC and GTD only, got %s", tif)
		}
		return map[string]interface{}{cfgStopLimit: stopCfg}, nil
	}
	switch {
	case postOnly && tif != "" && tif != banexg.TimeInForceGTC:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly orders are good-till-cancel")
	case tif == banexg.TimeInForceIOC:
		return map[string]interface{}{cfgLimitIoc: strs("base_size", baseStr, "limit_price", limit)}, nil
	case tif == banexg.TimeInForceFOK:
		return map[string]interface{}{cfgLimitFok: strs("base_size", baseStr, "limit_price", limit)}, nil
	case tif == banexg.TimeInForceGTD:
		cfg := strs("base_size", baseStr, "limit_price", limit, "end_time", endTime)
		cfg["post_only"] = postOnly
		return map[string]interface{}{cfgLimitGtd: cfg}, nil
	}
	cfg := strs("base_size", baseStr, "limit_price", limit)
	cfg["post_only"] = postOnly
	return map[string]interface{}{cfgLimitGtc: cfg}, nil
}

// CreateOrder places a spot order. The client order id (params clientOrderId) defaults to a random UUID, as
// Coinbase requires one. The returned order is built from the request (status open); Coinbase only answers the order id.
func (e *Coinbase) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	if err = banexg.RejectRenamed(args, "endTime", banexg.ParamGoodTillDate); err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdCost|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdTriggerDir|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	cid := opts.ClientOrderID
	if cid == "" {
		cid = newClientOrderID()
	}
	cfg, err := e.orderConfig(market, odType, side, amount, price, opts)
	if err != nil {
		return nil, err
	}
	args["client_order_id"], args["product_id"], args["side"] = cid, market.ID, strings.ToUpper(side)
	args["order_configuration"] = cfg
	send.Mark(cid)
	res, info, err := banexg.RequestItem[NewOrderRes](e.Exchange, "CreateOrder", MethodPostOrder, args)
	if err != nil {
		return nil, err
	}
	if !res.Success {
		er := res.ErrorResponse
		msg := er.ErrorDetails
		if msg == "" {
			msg = er.Message
		}
		return nil, newError(er.FailureReason, msg, errs.CodeOrderRejected)
	}
	now := e.MilliSeconds()
	od := &banexg.Order{
		Info: info, ID: res.SuccessResponse.OrderId, ClientOrderID: cid, Timestamp: now, LastUpdateTimestamp: now,
		Status: banexg.OdStatusOpen, Symbol: market.Symbol, Type: odType, Side: side, Price: price, Amount: amount, Remaining: amount,
	}
	if odType == banexg.OdTypeMarket {
		od.Price = 0
	}
	return od, nil
}

// EditOrder changes the size and/or price of an open GTC limit order and returns the refreshed order.
func (e *Coinbase) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if orderId == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	if _, err = e.ParseOrderOpts(args, market, 0); err != nil {
		return nil, err
	}
	args["order_id"] = orderId
	if amount > 0 {
		amt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["size"] = utils.FmtFloat(amt)
	}
	if price > 0 {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = utils.FmtFloat(p)
	}
	res, _, err := banexg.RequestItem[EditOrderRes](e.Exchange, "EditOrder", MethodEditOrder, args)
	if err != nil {
		return nil, err
	}
	if !res.Success {
		reason := ""
		if len(res.Errors) > 0 {
			reason = res.Errors[0].EditFailureReason
		}
		return nil, newError(reason, "edit order failed: "+reason, errs.CodeOrderRejected)
	}
	return e.FetchOrder(symbol, orderId, params)
}

// CancelOrder requests the cancellation; the returned order only carries id, symbol and status canceling.
func (e *Coinbase) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	args["order_ids"] = []string{id}
	res, info, err := banexg.RequestItem[CancelRes](e.Exchange, "CancelOrder", MethodCancelOrder, args)
	if err != nil {
		return nil, err
	}
	if len(res.Results) == 0 || !res.Results[0].Success {
		reason := "empty cancel result"
		if len(res.Results) > 0 {
			reason = res.Results[0].FailureReason
		}
		return nil, newError(reason, "cancel order failed: "+reason, errs.CodeOrderNotCancelable)
	}
	return &banexg.Order{Info: info, ID: id, Symbol: market.Symbol, Status: banexg.OdStatusCanceling, LastUpdateTimestamp: e.MilliSeconds()}, nil
}

func (e *Coinbase) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	args["order_id"] = id
	res, info, err := banexg.RequestItem[OrderRes](e.Exchange, "FetchOrder", MethodGetOrder, args)
	if err != nil {
		return nil, err
	}
	if res.Order == nil {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", id)
	}
	orderInfo, _ := info.Map()["order"].(map[string]interface{})
	return parseOrder(e, res.Order, banexg.InfoOf(orderInfo)), nil
}

// FetchOrders lists orders of every status in ascending creation time (symbol optional); since/ParamUntil bound
// the creation time; limit keeps the earliest orders after since, else the latest.
func (e *Coinbase) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOrders", symbol, since, limit, params, nil)
}

// FetchOpenOrders lists orders with status OPEN.
func (e *Coinbase) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOpenOrders", symbol, since, limit, params, []string{orderStatusOpn})
}

func (e *Coinbase) listOrders(caller, symbol string, since int64, limit int, params map[string]interface{}, status []string) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if symbol != "" {
		var market *banexg.Market
		var err *errs.Error
		if args, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, err
		}
		args["product_ids"] = []string{market.ID}
	} else if _, _, err := e.LoadArgsMarketType(args); err != nil {
		return nil, err
	}
	if len(status) > 0 {
		args["order_status"] = status
	}
	if since > 0 {
		args["start_date"] = msToRFC3339(since)
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["end_date"] = msToRFC3339(until)
	}
	args["limit"] = pageSize(limit)
	var res []*banexg.Order
	for {
		page, info, err := banexg.RequestItem[OrdersRes](e.Exchange, caller, MethodGetOrders, utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		rows, _ := info.Map()["orders"].([]interface{})
		for i, o := range page.Orders {
			var oi *banexg.Info
			if i < len(rows) {
				m, _ := rows[i].(map[string]interface{})
				oi = banexg.InfoOf(m)
			}
			res = append(res, parseOrder(e, o, oi))
		}
		// pages come newest first: with since the earliest limit orders sit on the last page, so walk them all
		if !page.HasNext || page.Cursor == "" || page.Cursor == args["cursor"] || since <= 0 && limit > 0 && len(res) >= limit {
			break
		}
		args["cursor"] = page.Cursor
	}
	return clipOrders(res, since, limit), nil
}

// clipOrders turns orders listed newest first into ascending order and keeps the earliest limit orders
// after since, or the latest limit orders without since.
func clipOrders(res []*banexg.Order, since int64, limit int) []*banexg.Order {
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
	return utils.Clip(res, since <= 0, limit)
}

func pageSize(limit int) int {
	if limit <= 0 || limit > 1000 {
		return 1000
	}
	return limit
}

func orderStatus(status string, filled float64) string {
	switch status {
	case "FILLED":
		return banexg.OdStatusFilled
	case "CANCELLED":
		return banexg.OdStatusCanceled
	case "CANCEL_QUEUED":
		return banexg.OdStatusCanceling
	case "EXPIRED":
		return banexg.OdStatusExpired
	case "FAILED":
		return banexg.OdStatusRejected
	}
	if filled > 0 { // OPEN, PENDING, QUEUED, EDIT_QUEUED
		return banexg.OdStatusPartFilled
	}
	return banexg.OdStatusOpen
}

func orderType(coinbaseType string, postOnly bool) string {
	switch coinbaseType {
	case "MARKET":
		return banexg.OdTypeMarket
	case "STOP_LIMIT":
		return banexg.OdTypeStopLimit
	}
	return banexg.OdTypeLimit
}

func parseOrder(e *Coinbase, o *Order, info *banexg.Info) *banexg.Order {
	var cfg OrderCfg
	for _, c := range o.OrderConfiguration {
		cfg = c
	}
	symbol, quote := o.ProductId, ""
	if m := e.MarketByID(o.ProductId, banexg.MarketSpot); m != nil {
		symbol, quote = m.Symbol, m.Quote
	}
	filled := float64(o.FilledSize)
	status := orderStatus(o.Status, filled)
	amount := float64(cfg.BaseSize)
	if amount == 0 { // sized in quote (market buys): the base amount is only known once filled
		amount = filled
	}
	remaining := 0.0
	if !banexg.IsOrderDone(status) {
		remaining = math.Max(amount-filled, 0)
	}
	var fee *banexg.Fee
	if o.TotalFees != 0 {
		fee = &banexg.Fee{Currency: quote, Cost: float64(o.TotalFees)}
	}
	return &banexg.Order{
		Info:                info,
		ID:                  o.OrderId,
		ClientOrderID:       o.ClientOrderId,
		Timestamp:           utils.ParseTimeMs(o.CreatedTime),
		LastTradeTimestamp:  utils.ParseTimeMs(o.LastFillTime),
		LastUpdateTimestamp: max(utils.ParseTimeMs(o.LastFillTime), utils.ParseTimeMs(o.CreatedTime)),
		Status:              status,
		Symbol:              symbol,
		Type:                orderType(o.OrderType, cfg.PostOnly),
		TimeInForce:         tifNames[o.TimeInForce],
		Side:                strings.ToLower(o.Side),
		Price:               float64(cfg.LimitPrice),
		Average:             float64(o.AverageFilledPrice),
		Amount:              amount,
		Filled:              filled,
		Remaining:           remaining,
		StopPrice:           float64(cfg.StopPrice),
		Cost:                float64(o.FilledValue),
		PostOnly:            cfg.PostOnly,
		Fee:                 fee,
	}
}
