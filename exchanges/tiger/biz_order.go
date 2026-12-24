package tiger

import (
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// orderOpts are the standard CreateOrder options of Tiger stock orders.
const orderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdTrigger | banexg.OrdCost | banexg.OrdSession | banexg.OrdGTD | banexg.OrdTrailing

// sessionTypes maps OrdSession* to trading_session_type; all but the regular session also set outside_rth.
var sessionTypes = map[string]string{banexg.OrdSessionExt: "PRE_RTH_POST", banexg.OrdSessionNight: "OVERNIGHT", banexg.OrdSessionAll: "FULL"}

// checkTif validates time_in_force: DAY (default), GTC, GTD (needs ParamGoodTillDate) or OPG (auction orders).
// A GoodTillDate without timeInForce means GTD.
func checkTif(tif string, gtd int64, def string) (string, *errs.Error) {
	if tif == "" {
		if tif = def; gtd > 0 {
			tif = "GTD"
		}
	}
	switch tif {
	case "DAY", "GTC", "GTD", "OPG":
		return tif, nil
	}
	return "", errs.NewMsg(banexg.TifCode(tif), "tiger orders support time in force DAY, GTC, GTD and OPG, not %q", tif)
}

// tickPrice rounds to the tick table of a contract. Markets listed without contract details (no Stock) only carry a
// guessed tick, so their prices are left alone.
func (e *Tiger) tickPrice(m *banexg.Market, price float64) float64 {
	if m.Stock != nil {
		if res, err := e.PrecPrice(m, price); err == nil {
			return res
		}
	}
	return roundN(price)
}

// setQuantity sets total_quantity (+ total_quantity_scale for fractional shares) or, with params[ParamCost], the
// cash amount to trade.
func setQuantity(body map[string]interface{}, amount, cost float64) *errs.Error {
	if cost > 0 {
		body["cash_amount"] = roundN(cost)
		return nil
	}
	if amount <= 0 {
		return errs.NewMsg(errs.CodeParamInvalid, "order amount must be positive")
	}
	qty, scale, err := splitQty(amount)
	if err != nil {
		return err
	}
	body["total_quantity"] = qty
	if scale > 0 {
		body["total_quantity_scale"] = scale
	}
	return nil
}

// orderBody builds the place_order business fields (without account and order_id). Params not consumed here pass
// through as order fields (e.g. adjust_limit).
func orderBody(e *Tiger, market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	typ, ok := orderTypeMap[strings.ToLower(odType)]
	if !ok {
		typ = strings.ToUpper(odType)
		if _, known := baseTypeMap[typ]; !known {
			return nil, errs.NewMsg(errs.CodeNotSupport, "tiger does not support order type %q", odType)
		}
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	opts, err := e.ParseOrderOpts(args, market, orderOpts) // postOnly/reduceOnly are NotSupport
	if err != nil {
		return nil, err
	}
	if opts.TriggerPrice > 0 && typ != "STP" && typ != "STP_LMT" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market or stop_limit order, got %s", banexg.ParamTriggerPrice, odType)
	}
	if typ != "TRAIL" && (opts.CallbackRate != 0 || opts.TrailingDistance != 0) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "trailing options need a %s order, got %s", banexg.OdTypeTrailingStopMarket, odType)
	}
	if opts.TrailingStep != 0 || opts.Trailing || opts.ActivationPrice != 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tiger trailing stops only take %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	tif, err := checkTif(opts.TimeInForce, opts.GoodTillDate, e.DefaultTif(market))
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{
		"symbol": market.ID, "currency": market.Quote, "sec_type": "STK", "action": strings.ToUpper(side),
		"order_type": typ, "time_in_force": tif,
	}
	if tif == "GTD" {
		if opts.GoodTillDate <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "gtd orders need params %s (unix ms)", banexg.ParamGoodTillDate)
		}
		body["expire_time"] = opts.GoodTillDate
	}
	if err = setQuantity(body, amount, opts.Cost); err != nil {
		return nil, err
	}
	trigger := opts.TriggerPrice
	needPrice := func(key string, price float64, what string) *errs.Error {
		if price <= 0 {
			return errs.NewMsg(errs.CodeParamRequired, "tiger order needs %s", what)
		}
		body[key] = e.tickPrice(market, price)
		return nil
	}
	switch typ {
	case "LMT", "AL":
		err = needPrice("limit_price", price, "a limit price")
	case "STP":
		if trigger <= 0 {
			trigger = price // a plain stop order may carry its stop price as the order price
		}
		err = needPrice("aux_price", trigger, "a stop price (triggerPrice)")
	case "STP_LMT":
		if err = needPrice("aux_price", trigger, "a stop price (triggerPrice)"); err == nil {
			err = needPrice("limit_price", price, "a limit price")
		}
	case "TRAIL":
		percent, amt := opts.CallbackRate, opts.TrailingDistance
		if (percent > 0) == (amt > 0) {
			return nil, errs.NewMsg(errs.CodeParamRequired, "trailing stop needs exactly one of %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
		}
		if percent > 0 {
			body["trailing_percent"] = roundN(percent) // 0-100
		} else {
			body["aux_price"] = roundN(amt)
		}
	}
	if err != nil {
		return nil, err
	}
	if typ == "AM" || typ == "AL" { // tigeropen auction_limit_order / auction_market_order send outside_rth=True
		body["outside_rth"] = true
	}
	if opts.Session != banexg.OrdSessionRegular {
		if marketOf(market) != MktUS {
			return nil, errs.NewMsg(errs.CodeNotSupport, "tiger supports order sessions for US stocks only, got %q", opts.Session)
		}
		if body["trading_session_type"] = sessionTypes[opts.Session]; opts.Session != banexg.OrdSessionNight {
			body["outside_rth"] = true
		}
	}
	if opts.ClientOrderID != "" {
		body["user_mark"] = opts.ClientOrderID
	}
	delete(args, banexg.ParamAccount)
	for k, v := range args { // pass-through fields
		body[k] = v
	}
	return body, nil
}

// CreateOrder places an order: `order_no` first reserves the account order number, then `place_order` sends it.
// The ack only carries ids, so the result holds the submitted values with status open; the final status comes from
// FetchOrder. Order.ID is the global order id (`id`); params[banexg.ParamClientOrderId] is stored as user_mark.
func (e *Tiger) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	acc, err := e.accountID(args)
	if err != nil {
		return nil, err
	}
	delete(args, ParamAccountID)
	body, err := orderBody(e, market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	accArgs := banexg.AccParams(params, ParamAccountID, acc)
	no, err := requestTo[OrderAck](e, "CreateOrder", MethodOrderNo, accArgs)
	if err != nil {
		return nil, err
	}
	if n, err_ := strconv.ParseInt(string(no.OrderID), 10, 64); err_ == nil {
		body["order_id"] = n
	}
	for k, v := range accArgs {
		body[k] = v
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	raw, err := e.RequestData("CreateOrder", MethodPlaceOrder, body)
	if err != nil {
		return nil, err
	}
	var ack OrderAck
	if err = utils.UnmarshalTo(raw, &ack); err != nil {
		return nil, err
	}
	id := string(ack.ID)
	if id == "" {
		id = string(ack.OrderID)
	}
	od := &banexg.Order{
		ID: id, ClientOrderID: strOf(body["user_mark"]), Symbol: market.Symbol, Timestamp: e.MilliSeconds(),
		Status: banexg.OdStatusOpen, Side: strings.ToLower(side), Type: orderBaseType(strOf(body["order_type"])),
		TimeInForce: strOf(body["time_in_force"]), Amount: amount, Price: numOf(body["limit_price"]),
		TriggerPrice: numOf(body["aux_price"]), Remaining: amount,
		Info: banexg.InfoOf(map[string]interface{}{"id": id, "orderId": string(ack.OrderID)}),
	}
	od.StopPrice = od.TriggerPrice
	od.Datetime = utils.ISO8601(od.Timestamp)
	return od, nil
}

func strOf(v interface{}) string {
	s, _ := v.(string)
	return s
}

func numOf(v interface{}) float64 {
	f, _ := v.(float64)
	return f
}

// parseID turns an order id into the JSON number the API expects.
func parseID(id string) (int64, *errs.Error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "invalid tiger order id %q", id)
	}
	return n, nil
}

// EditOrder replaces quantity and/or price of an open order. price is the new limit price, or the new stop price
// of a plain stop order; params[banexg.ParamTriggerPrice] sets the stop price of a stop limit order. Tiger needs
// the whole order again, so the current order is fetched first. id is the global order id.
func (e *Tiger) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	id, err := parseID(orderId)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	raw, err := e.queryOrderRaw(args, id)
	if err != nil {
		return nil, err
	}
	var cur Order
	if err = utils.UnmarshalTo(raw, &cur); err != nil {
		return nil, err
	}
	acc, err := e.accountID(args)
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{
		"id": id, "symbol": market.ID, "currency": market.Quote, "sec_type": "STK", "action": cur.Action,
		"order_type": cur.OrderType, "time_in_force": cur.TimeInForce,
	}
	if n, err_ := strconv.ParseInt(string(cur.OrderID), 10, 64); err_ == nil {
		body["order_id"] = n
	}
	if cur.OutsideRth != nil {
		body["outside_rth"] = *cur.OutsideRth
	}
	curQty, curScale := cur.TotalQuantity, cur.TotalQuantityScale
	if amount > 0 {
		qty, scale, err := splitQty(amount)
		if err != nil {
			return nil, err
		}
		curQty, curScale = utils.Num(qty), utils.Num(scale)
	}
	body["total_quantity"] = int64(curQty)
	if curScale > 0 {
		body["total_quantity_scale"] = int64(curScale)
	}
	if cur.LimitPrice != 0 {
		body["limit_price"] = float64(cur.LimitPrice)
	}
	if cur.AuxPrice != 0 {
		body["aux_price"] = float64(cur.AuxPrice)
	}
	if cur.TrailingPercent != 0 {
		body["trailing_percent"] = float64(cur.TrailingPercent)
	}
	trigger := opts.TriggerPrice
	if trigger > 0 {
		if cur.OrderType != "STP" && cur.OrderType != "STP_LMT" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s applies to stop orders, order %s is %s", banexg.ParamTriggerPrice, orderId, cur.OrderType)
		}
		body["aux_price"] = e.tickPrice(market, trigger)
	}
	changed := amount > 0 || trigger > 0
	if price > 0 {
		switch cur.OrderType {
		case "MKT", "TRAIL", "AM": // market types take no price
		case "STP":
			if trigger <= 0 {
				body["aux_price"], changed = e.tickPrice(market, price), true
			}
		default:
			body["limit_price"], changed = e.tickPrice(market, price), true
		}
	}
	if !changed {
		return nil, errs.NewMsg(errs.CodeParamRequired, "EditOrder needs a new amount or price")
	}
	body[ParamAccountID] = acc
	if a, ok := params[banexg.ParamAccount]; ok {
		body[banexg.ParamAccount] = a
	}
	if _, err = e.RequestData("EditOrder", MethodModifyOrder, body); err != nil {
		return nil, err
	}
	newAmt := joinQty(curQty, curScale)
	return &banexg.Order{
		ID: orderId, Symbol: market.Symbol, Side: strings.ToLower(side), Status: banexg.OdStatusOpen, Amount: newAmt,
		Remaining: newAmt, Price: numOf(body["limit_price"]), TriggerPrice: numOf(body["aux_price"]),
		Type: orderBaseType(cur.OrderType), Timestamp: e.MilliSeconds(),
	}, nil
}

// CancelOrder requests the cancel; the order is canceling until a query confirms it. id is the global order id.
func (e *Tiger) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	n, err := parseID(id)
	if err != nil {
		return nil, err
	}
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	args["id"] = n
	if _, err = e.RequestData("CancelOrder", MethodCancelOrder, args); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling}, nil
}

// queryOrderRaw returns the JSON of one order by global id.
func (e *Tiger) queryOrderRaw(params map[string]interface{}, id int64) (json.RawMessage, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	args["id"] = id
	raw, err := e.RequestData("FetchOrder", MethodOrders, args)
	if err != nil {
		return nil, err
	}
	rows, _, err := splitOrders(raw)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %d not found", id)
	}
	return rows[0], nil
}

// splitOrders reads the orders of a response: a page {"items":[..]} or one order object.
func splitOrders(raw json.RawMessage) ([]json.RawMessage, string, *errs.Error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, "", nil
	}
	var page ItemPage
	if err := utils.UnmarshalTo(raw, &page); err != nil {
		return nil, "", err
	}
	if page.Items != nil {
		return page.Items, page.NextPageToken, nil
	}
	var probe struct {
		Symbol string `json:"symbol"`
	}
	if utils.UnmarshalTo(raw, &probe) == nil && probe.Symbol != "" {
		return []json.RawMessage{raw}, "", nil
	}
	return nil, "", nil
}

// FetchOrder queries an order by global id.
func (e *Tiger) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	n, err := parseID(id)
	if err != nil {
		return nil, err
	}
	raw, err := e.queryOrderRaw(params, n)
	if err != nil {
		return nil, err
	}
	o, info, err := utils.DecodeItem[Order](raw)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

// FetchOpenOrders lists the unfilled orders (active_orders), ascending by time.
func (e *Tiger) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOpenOrders", MethodActiveOrder, symbol, since, limit, params)
}

// FetchOrders lists orders of all states ascending. Without since the last 90 days are searched and the newest
// `limit` returned; params["until"] (ms) bounds the end.
func (e *Tiger) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOrders", MethodOrders, symbol, since, limit, params)
}

func (e *Tiger) listOrders(caller, method, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["market"] = "ALL"
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		args["symbol"], args["market"] = m.ID, marketOf(m)
	}
	start := since
	if start <= 0 && method == MethodOrders {
		start = e.MilliSeconds() - ordersWindow*24*int64(time.Hour/time.Millisecond)
	}
	if start > 0 {
		args["start_date"] = start
	}
	if until > 0 {
		args["end_date"] = until
	}
	if method == MethodOrders {
		args["limit"] = ordersPageSize
	}
	var res []*banexg.Order
	for {
		raw, err := e.RequestData(caller, method, args)
		if err != nil {
			return nil, err
		}
		rows, next, err := splitOrders(raw)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			o, info, err := utils.DecodeItem[Order](row)
			if err != nil {
				return nil, err
			}
			res = append(res, e.parseOrder(o, info))
		}
		if next == "" || len(rows) == 0 {
			break
		}
		args["page_token"] = next
	}
	res = slices.DeleteFunc(res, func(o *banexg.Order) bool {
		return since > 0 && o.Timestamp < since || until > 0 && o.Timestamp > until
	})
	sort.SliceStable(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

func orderBaseType(t string) string {
	if b, ok := baseTypeMap[t]; ok {
		return b
	}
	return strings.ToLower(t)
}

// orderStatus maps a Tiger status (name or integer code) and the fill state to a banexg status.
func orderStatus(raw string, filled, amount float64) string {
	name := strings.ToUpper(strings.ReplaceAll(raw, "_", ""))
	if n, ok := numStatus[raw]; ok {
		name = n
	}
	status, ok := statusMap[name]
	if !ok {
		return strings.ToLower(raw)
	}
	if status == banexg.OdStatusOpen && filled > 0 && filled < amount {
		return banexg.OdStatusPartFilled
	}
	return status
}

func (e *Tiger) parseOrder(o *Order, info *banexg.Info) *banexg.Order {
	amount, filled := joinQty(o.TotalQuantity, o.TotalQuantityScale), joinQty(o.FilledQuantity, o.FilledQuantityScale)
	avg := float64(o.AvgFillPrice)
	id := string(o.ID)
	if id == "" {
		id = string(o.OrderID)
	}
	ts := int64(o.OpenTime)
	od := &banexg.Order{
		Info: info, ID: id, ClientOrderID: o.UserMark, Datetime: utils.ISO8601(ts), Timestamp: ts,
		LastTradeTimestamp: int64(o.LatestTime), LastUpdateTimestamp: max(int64(o.UpdateTime), int64(o.LatestTime)),
		Status: orderStatus(string(o.Status), filled, amount), Symbol: e.symbolOf(o.Market, o.Symbol),
		Type: orderBaseType(o.OrderType), TimeInForce: o.TimeInForce, Side: strings.ToLower(o.Action),
		Price: float64(o.LimitPrice), Average: avg, Amount: amount, Filled: filled, Cost: filled * avg,
		TriggerPrice: float64(o.AuxPrice), StopPrice: float64(o.AuxPrice),
	}
	if o.OutsideRth != nil && *o.OutsideRth && o.Market == MktUS { // HK auction orders also carry outsideRth
		od.Session = banexg.OrdSessionExt
	}
	if o.OrderType == "TRAIL" {
		od.TriggerPrice, od.StopPrice = 0, 0
	}
	if amount > 0 {
		od.Remaining = math.Max(amount-filled, 0)
	}
	if o.Commission != 0 {
		od.Fee = &banexg.Fee{Currency: o.Currency, Cost: float64(o.Commission)}
	}
	return od
}
