package alpaca

import (
	"cmp"
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const ordersPageMax = 500

// alpacaOrderOpts are the standard CreateOrder options of Alpaca stock orders.
const alpacaOrderOpts = banexg.OrdClientID | banexg.OrdTifDefault | banexg.OrdTrigger | banexg.OrdCost | banexg.OrdSession | banexg.OrdTrailing

// orderTif maps a time in force name to Alpaca's time_in_force (day/gtc/opg/cls/ioc/fok).
func orderTif(name string) (string, *errs.Error) {
	if tif, ok := stockTifMap[name]; ok {
		return tif, nil
	}
	return "", errs.NewMsg(errs.CodeNotSupport, "alpaca does not support time in force %q", name)
}

// orderBody builds the POST /v2/orders body. Params that are not consumed here (order_class, take_profit,
// stop_loss, ...) pass through as Alpaca fields. Quantity is in shares; params[banexg.ParamCost] orders
// a dollar amount (market, day only) instead.
func (e *Alpaca) orderBody(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	typ, ok := orderTypeMap[strings.ToLower(odType)]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "alpaca does not support order type %q", odType)
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	opts, err := e.ParseOrderOpts(args, market, alpacaOrderOpts) // postOnly/reduceOnly/GTD/positionSide... are NotSupport
	if err != nil {
		return nil, err
	}
	if opts.TriggerPrice > 0 && typ != AlpStop && typ != AlpStopLimit {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market or stop_limit order, got %s", banexg.ParamTriggerPrice, odType)
	}
	if typ != AlpTrailingStop && (opts.CallbackRate != 0 || opts.TrailingDistance != 0) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "trailing options need a %s order, got %s", banexg.OdTypeTrailingStopMarket, odType)
	}
	if opts.TrailingStep != 0 || opts.Trailing || opts.ActivationPrice != 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "alpaca trailing stops only take %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	tif, err := orderTif(opts.TimeInForce) // DAY unless the TimeInForce option says otherwise
	if err != nil {
		return nil, err
	}
	args["symbol"], args["side"], args["type"], args["time_in_force"] = market.ID, side, typ, tif
	if cost := opts.Cost; cost > 0 {
		if typ != AlpMarket {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "alpaca notional orders must be market orders")
		}
		if cost, err = e.PrecCost(market, cost); err != nil {
			return nil, err
		}
		args["notional"] = utils.FmtFloat(cost)
	} else {
		qty, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		if qty <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "order amount %v is below the minimum quantity (%v)", amount, market.Precision.Amount)
		}
		args["qty"] = utils.FmtFloat(qty)
	}
	trigger := opts.TriggerPrice
	switch typ {
	case AlpLimit:
		err = setPrice(args, "limit_price", price)
	case AlpStop:
		if trigger <= 0 {
			trigger = price // a plain stop order may carry its stop price as the order price
		}
		err = setPrice(args, "stop_price", trigger)
	case AlpStopLimit:
		if err = setPrice(args, "stop_price", trigger); err == nil {
			err = setPrice(args, "limit_price", price)
		}
	case AlpTrailingStop:
		err = setTrail(args, "trail_percent", opts.CallbackRate, opts.TrailingDistance)
	}
	if err != nil {
		return nil, err
	}
	switch opts.Session {
	case banexg.OrdSessionRegular:
	case banexg.OrdSessionExt:
		args["extended_hours"] = true
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "alpaca supports session %q and %q only, got %q", banexg.OrdSessionRegular, banexg.OrdSessionExt, opts.Session)
	}
	if cid := opts.ClientOrderID; cid != "" {
		if len(cid) > 128 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "alpaca client order id is at most 128 characters")
		}
		args["client_order_id"] = cid
	}
	return args, nil
}

func setPrice(args map[string]interface{}, key string, price float64) *errs.Error {
	if price <= 0 {
		return errs.NewMsg(errs.CodeParamRequired, "alpaca order needs %s (price / %s)", key, banexg.ParamTriggerPrice)
	}
	args[key] = utils.FmtFloat(roundPrice(price))
	return nil
}

// setTrail sets exactly one of the percent trail (key) or the dollar trail (trail_price).
func setTrail(args map[string]interface{}, key string, percent, dollar float64) *errs.Error {
	if (percent > 0) == (dollar > 0) {
		return errs.NewMsg(errs.CodeParamRequired, "trailing stop needs exactly one of %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	if percent > 0 {
		args[key] = utils.FmtFloat(percent)
	} else {
		args["trail_price"] = utils.FmtFloat(roundPrice(dollar))
	}
	return nil
}

func (e *Alpaca) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	body, err := e.orderBody(market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	o, info, err := banexg.RequestItem[Order](e.Exchange, "CreateOrder", MethodPostOrder, body)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

// EditOrder replaces an order (PATCH); Alpaca gives the replacement a new id. Only whole share quantities can
// change, and notional orders cannot be replaced. price is the new limit price, or the new stop price of a stop
// order, or the new trail of a trailing stop; params[banexg.ParamTriggerPrice] sets the stop price of a stop limit order.
func (e *Alpaca) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	args["order_id"] = orderId
	opts, err := e.ParseOrderOpts(args, nil, banexg.OrdClientID|banexg.OrdTif|banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	if opts.TimeInForce != "" {
		if args["time_in_force"], err = orderTif(opts.TimeInForce); err != nil {
			return nil, err
		}
	}
	if amount > 0 {
		if amount != math.Trunc(amount) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "alpaca can only change an order to a whole quantity, got %v", amount)
		}
		args["qty"] = utils.FmtFloat(amount)
	}
	trigger := opts.TriggerPrice
	if trigger > 0 {
		args["stop_price"] = utils.FmtFloat(roundPrice(trigger))
	}
	if price > 0 {
		old, err := e.FetchOrder(symbol, orderId, nil)
		if err != nil {
			return nil, err
		}
		key := map[string]string{banexg.OdTypeStopMarket: "stop_price", banexg.OdTypeTrailingStopMarket: "trail"}[old.Type]
		if key == "" {
			key = "limit_price"
		}
		if _, set := args[key]; !set { // a triggerPrice wins over price for the stop of a stop order
			args[key] = utils.FmtFloat(roundPrice(price))
		}
	}
	if opts.ClientOrderID != "" {
		args["client_order_id"] = opts.ClientOrderID
	}
	o, info, err := banexg.RequestItem[Order](e.Exchange, "EditOrder", MethodPatchOrder, args)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

// CancelOrder requests the cancel (204, no body); the order is pending_cancel until the stream confirms it.
func (e *Alpaca) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	args["order_id"] = id
	if _, err := e.RequestData("CancelOrder", MethodDelOrder, args); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling}, nil
}

// FetchOrder queries an order by id, or by params[banexg.ParamClientOrderId] when id is empty.
func (e *Alpaca) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	method := MethodGetOrder
	if cid := utils.PopMapVal(args, banexg.ParamClientOrderId, ""); id == "" {
		if cid == "" {
			return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
		}
		method, args["client_order_id"] = MethodGetOrderByCid, cid
	} else {
		args["order_id"] = id
	}
	o, info, err := banexg.RequestItem[Order](e.Exchange, "FetchOrder", method, args)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

func (e *Alpaca) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOrders", "all", symbol, since, limit, params)
}

func (e *Alpaca) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOpenOrders", "open", symbol, since, limit, params)
}

// listOrders pages GET /v2/orders ascending by submit time. params["until"] (ms) bounds the end.
func (e *Alpaca) listOrders(caller, status, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["status"], args["direction"] = status, "asc"
	if symbol != "" {
		markets, err := e.SymbolMarkets([]string{symbol})
		if err != nil {
			return nil, err
		}
		args["symbols"] = markets[0].ID
	}
	if since > 0 {
		args["after"] = isoMS(since - 1) // after is exclusive
	}
	if until > 0 {
		args["until"] = isoMS(until + 1) // until is exclusive
	}
	var res []*banexg.Order
	for {
		args["limit"] = ordersPageMax
		if limit > 0 {
			args["limit"] = min(limit-len(res), ordersPageMax)
		}
		items, infos, err := banexg.RequestList[Order](e.Exchange, caller, MethodGetOrders, args)
		if err != nil {
			return nil, err
		}
		for i, o := range items {
			res = append(res, e.parseOrder(o, infos[i]))
		}
		if len(items) < args["limit"].(int) || limit > 0 && len(res) >= limit {
			return res, nil
		}
		// the exact time of the last order: truncating it to ms would return it again
		args["after"] = cmp.Or(items[len(items)-1].SubmittedAt, isoMS(res[len(res)-1].Timestamp))
	}
}

func (e *Alpaca) parseOrder(o *Order, info *banexg.Info) *banexg.Order {
	ts := utils.ParseTimeMs(o.SubmittedAt)
	if ts == 0 {
		ts = utils.ParseTimeMs(o.CreatedAt)
	}
	status, ok := statusMap[o.Status]
	if !ok {
		status = o.Status
	}
	amount, filled, avg := float64(o.Qty), float64(o.FilledQty), float64(o.FilledAvgPrice)
	od := &banexg.Order{
		Info:                info,
		ID:                  o.Id,
		ClientOrderID:       o.ClientOrderId,
		Datetime:            utils.ISO8601(ts),
		Timestamp:           ts,
		LastTradeTimestamp:  utils.ParseTimeMs(o.FilledAt),
		LastUpdateTimestamp: utils.ParseTimeMs(o.UpdatedAt),
		Status:              status,
		Symbol:              e.SymbolByID(o.Symbol, ""),
		Type:                baseTypeMap[o.Type],
		TimeInForce:         strings.ToUpper(o.TimeInForce),
		Side:                o.Side,
		Price:               float64(o.LimitPrice),
		Average:             avg,
		Amount:              amount,
		Filled:              filled,
		TriggerPrice:        float64(o.StopPrice),
		StopPrice:           float64(o.StopPrice),
		Cost:                filled * avg,
	}
	if o.ExtendedHours {
		od.Session = banexg.OrdSessionExt
	}
	if amount > 0 {
		od.Remaining = math.Max(amount-filled, 0)
	}
	return od
}
