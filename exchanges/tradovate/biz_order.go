package tradovate

import (
	"cmp"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// orderTypesIn maps banexg order types to API types. Stop orders take their stop price from
// params[triggerPrice] (stop_market: the price argument when absent).
var orderTypesIn = map[string]string{banexg.OdTypeMarket: tvMarket, banexg.OdTypeLimit: tvLimit,
	banexg.OdTypeStopMarket: tvStop, banexg.OdTypeStopLimit: tvStopLimit}

func (a *acct) command(method string, body map[string]interface{}, params map[string]interface{}) (*orderResult, *errs.Error) {
	if _, ok := params["text"]; ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "params[text] is now params[%s]", banexg.ParamComment)
	}
	body["isAutomated"] = utils.PopMapVal(params, ParamIsAutomated, true)
	if v := utils.PopMapVal(params, ParamOperatorID, ""); v != "" {
		body["customTag50"] = v
	}
	if v := utils.PopMapVal(params, banexg.ParamComment, ""); v != "" {
		body["text"] = v
	}
	var res orderResult
	if err := a.call(method, body, &res); err != nil {
		if err.Code == errs.CodeTimeout || err.Code == errs.CodeNetFail {
			err = errs.NewMsg(errs.CodeExecutionUnknown, "no answer to %s: %s", method, err.Message())
		}
		return nil, err
	}
	return &res, nil
}

// checkTrigger rejects a trigger price on an order type that has no stop price.
func checkTrigger(tvType string, trigger float64) *errs.Error {
	if trigger > 0 && tvType != tvStop && tvType != tvStopLimit {
		return errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market or stop_limit order, got %s", banexg.ParamTriggerPrice, tvType)
	}
	return nil
}

// priceBody puts price and stop price of an order into the request.
func (e *Tradovate) priceBody(body map[string]interface{}, m *banexg.Market, odType string, price, trigger float64) *errs.Error {
	put := func(key string, v float64) *errs.Error {
		p, err := e.PrecPrice(m, v)
		if err != nil {
			return err
		}
		body[key] = p
		return nil
	}
	switch odType {
	case tvLimit:
		return put("price", price)
	case tvStop:
		if trigger == 0 {
			trigger = price
		}
		return put("stopPrice", trigger)
	case tvStopLimit:
		if trigger == 0 {
			return errs.NewMsg(errs.CodeParamRequired, "params[%s] is required for stop orders", banexg.ParamTriggerPrice)
		}
		if err := put("price", price); err != nil {
			return err
		}
		return put("stopPrice", trigger)
	}
	return nil
}

func (a *acct) orderLocal(m *banexg.Market, id int64, side, odType string, amount, price, trigger float64, clID string) *banexg.Order {
	now := a.e.MilliSeconds()
	return &banexg.Order{ID: str(id), ClientOrderID: clID, Timestamp: now, Datetime: fmtTime(now), LastUpdateTimestamp: now,
		Status: banexg.OdStatusOpen, Symbol: m.Symbol, Type: odType, Side: side, Price: price, Amount: amount, Remaining: amount,
		TriggerPrice: trigger, StopPrice: trigger, Info: banexg.InfoOf(map[string]interface{}{"orderId": id})}
}

// CreateOrder places an order. Amounts are whole contracts. Orders are flagged as automated (CME rule 536-B)
// unless params[isAutomated] is false. Trading requests are never retried automatically: CodeExecutionUnknown
// means the outcome must be checked (clientOrderId is sent as clOrdId).
func (e *Tradovate) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tvType, ok := orderTypesIn[odType]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "unsupported order type %q", odType)
	}
	action := "Buy"
	switch side {
	case banexg.OdSideSell:
		action = "Sell"
	case banexg.OdSideBuy:
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid side %q", side)
	}
	if amount < 1 || amount != math.Trunc(amount) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount must be a whole number of contracts, got %v", amount)
	}
	a, err := e.acctOf(args)
	if err != nil {
		return nil, err
	}
	acc, err := a.tradingAccount()
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdTrigger|banexg.OrdGTD|banexg.OrdComment)
	if err != nil {
		return nil, err
	}
	trigger, clID, tif := opts.TriggerPrice, opts.ClientOrderID, opts.TimeInForce
	if err = checkTrigger(tvType, trigger); err != nil {
		return nil, err
	}
	body := map[string]interface{}{"accountSpec": acc.Name, "accountId": acc.ID, "action": action, "symbol": m.ID,
		"orderQty": int64(amount), "orderType": tvType}
	if err = e.priceBody(body, m, tvType, price, trigger); err != nil {
		return nil, err
	}
	if clID != "" {
		body["clOrdId"] = clID
	}
	if opts.Comment != "" {
		body["text"] = opts.Comment
	}
	if tif != "" {
		name, ok := tifIn[strings.ToUpper(tif)]
		if !ok {
			return nil, errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce %q", tif)
		}
		body["timeInForce"] = name
	}
	if tif == banexg.TimeInForceGTD {
		if opts.GoodTillDate <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "timeInForce GTD needs params[%s] (unix ms)", banexg.ParamGoodTillDate)
		}
		body["expireTime"] = fmtTime(opts.GoodTillDate)
	} else if opts.GoodTillDate > 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs timeInForce GTD", banexg.ParamGoodTillDate)
	}
	send.Mark(clID)
	res, err := a.command(MethodPlaceOrder, body, args)
	if err != nil {
		return nil, err
	}
	return a.orderLocal(m, res.OrderID, side, odType, amount, price, trigger, clID), nil
}

// CancelOrder requests the cancellation of an order; the returned order is in the canceling state until the
// exchange confirms it.
func (e *Tradovate) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	oid, perr := strconv.ParseInt(id, 10, 64)
	if perr != nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order id %q", id)
	}
	args := utils.SafeParams(params)
	a, err := e.acctOf(args)
	if err != nil {
		return nil, err
	}
	if _, err = a.command(MethodCancelOrder, map[string]interface{}{"orderId": oid}, args); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling, Info: banexg.InfoOf(map[string]interface{}{"orderId": oid})}, nil
}

// EditOrder modifies quantity and prices of a working order. Fields given as zero keep their current value; the
// order type and time in force cannot change.
func (e *Tradovate) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	oid, perr := strconv.ParseInt(orderId, 10, 64)
	if perr != nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order id %q", orderId)
	}
	a, err := e.acctOf(args)
	if err != nil {
		return nil, err
	}
	var o Order
	if err = a.call(MethodOrderItem, map[string]interface{}{"id": orderId}, &o); err != nil {
		return nil, err
	}
	list, err := a.loadOrders(0, []Order{o})
	if err != nil {
		return nil, err
	}
	cur := list[0].v
	if cur == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "order %s has no version", orderId)
	}
	if amount == 0 {
		amount = cur.OrderQty
	}
	if amount < 1 || amount != math.Trunc(amount) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount must be a whole number of contracts, got %v", amount)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdTrigger|banexg.OrdComment)
	if err != nil {
		return nil, err
	}
	trigger := opts.TriggerPrice
	if err = checkTrigger(cur.OrderType, trigger); err != nil {
		return nil, err
	}
	if cur.OrderType == tvStop {
		trigger = cmp.Or(trigger, price) // as in CreateOrder, price is the stop when triggerPrice is absent
	}
	if price == 0 {
		price = cur.Price
	}
	trigger = cmp.Or(trigger, cur.StopPrice)
	body := map[string]interface{}{"orderId": oid, "orderQty": int64(amount), "orderType": cur.OrderType}
	if opts.Comment != "" {
		body["text"] = opts.Comment
	}
	if cur.TimeInForce != "" {
		body["timeInForce"] = cur.TimeInForce
	}
	if cur.ExpireTime != "" {
		body["expireTime"] = cur.ExpireTime
	}
	if err = e.priceBody(body, m, cur.OrderType, price, trigger); err != nil {
		return nil, err
	}
	if _, err = a.command(MethodModifyOrder, body, args); err != nil {
		return nil, err
	}
	od := a.orderLocal(m, oid, sideOf(o.Action), typeOut[cur.OrderType], amount, price, trigger, o.ClOrdID)
	od.Timestamp = ts(o.Timestamp)
	return od, nil
}
