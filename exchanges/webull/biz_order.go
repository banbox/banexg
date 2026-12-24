package webull

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// orderOpts are the standard CreateOrder options of Webull stock orders.
const orderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdTrigger | banexg.OrdCost | banexg.OrdSession | banexg.OrdGTD | banexg.OrdTrailing

// sessionMap maps OrdSession* to support_trading_session of a US order.
var sessionMap = map[string]string{banexg.OrdSessionRegular: "CORE", banexg.OrdSessionExt: "ALL", banexg.OrdSessionNight: "NIGHT", banexg.OrdSessionAll: "ALL_DAY"}

// checkTif validates time_in_force: DAY (default), GTC, or GTD with params[banexg.ParamGoodTillDate].
// A GoodTillDate without timeInForce means GTD.
func checkTif(tif string, gtd int64, def string) (string, *errs.Error) {
	if tif == "" {
		if tif = def; gtd > 0 {
			tif = "GTD"
		}
	}
	switch tif {
	case "DAY", "GTC", "GTD":
		return tif, nil
	}
	return "", errs.NewMsg(banexg.TifCode(tif), "webull stock orders support time in force DAY, GTC and GTD, not %q", tif)
}

// roundPrice rounds a price to what the market accepts: US 0.01 (0.0001 below $1), HK 0.001, A-share 0.01.
func roundPrice(m *banexg.Market, p float64) float64 {
	switch marketCode(m.Symbol) {
	case "HK":
		return math.Round(p*1e3) / 1e3
	case "US":
		if p < 1 {
			return math.Round(p*1e4) / 1e4
		}
	}
	return math.Round(p*100) / 100
}

// checkQty validates an order quantity instead of silently truncating it: whole multiples of the lot size
// (HK board lots; ODD_LOT_LIMIT is exempt), or a fractional US market order of at most one share.
func checkQty(m *banexg.Market, wbType string, amount float64) *errs.Error {
	switch {
	case amount <= 0:
		return errs.NewMsg(errs.CodeParamInvalid, "order amount must be positive")
	case amount != math.Trunc(amount):
		if frac, _ := m.Info.Map()["fractionable"].(bool); !frac || wbType != WbMarket || amount > 1 {
			return errs.NewMsg(errs.CodeParamInvalid, "fractional quantity %v needs a fractionable US stock, a market order and at most one share", amount)
		}
	case wbType != WbOddLotLimit && m.CheckBoardLot(amount) != nil:
		return errs.NewMsg(errs.CodeParamInvalid, "order amount %v is not a multiple of the lot size %v", amount, m.BoardLot())
	}
	return nil
}

// orderItem builds one element of new_orders. Params that are not consumed here (no_party_ids for HK BCAN,
// account_tax_type, ...) pass through as Webull fields. Quantity is in shares; params[banexg.ParamCost] orders a
// cash amount (US market orders, DAY) instead.
func (e *Webull) orderItem(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	typ, ok := orderTypeMap[strings.ToLower(odType)]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "webull does not support order type %q", odType)
	}
	mkt := marketCode(market.Symbol)
	if mkt == "HK" && typ == WbLimit {
		return nil, errs.NewMsg(errs.CodeNotSupport, "HK stocks have no plain limit order: use %q, %q or %q", "enhanced_limit", "at_auction_limit", "odd_lot_limit")
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell && side != "short" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	opts, err := e.ParseOrderOpts(args, market, orderOpts) // postOnly/reduceOnly are NotSupport
	if err != nil {
		return nil, err
	}
	if opts.TriggerPrice > 0 && typ != WbStop && typ != WbStopLimit {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market or stop_limit order, got %s", banexg.ParamTriggerPrice, odType)
	}
	if typ != WbTrailingStop && (opts.CallbackRate != 0 || opts.TrailingDistance != 0) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "trailing options need a %s order, got %s", banexg.OdTypeTrailingStopMarket, odType)
	}
	if opts.TrailingStep != 0 || opts.Trailing || opts.ActivationPrice != 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "webull trailing stops only take %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	tif, err := checkTif(opts.TimeInForce, opts.GoodTillDate, e.DefaultTif(market))
	if err != nil {
		return nil, err
	}
	cid := opts.ClientOrderID
	if cid == "" {
		cid = utils.RandHex(16) // within the 32 character limit
	} else if len(cid) > maxClientIDLen {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "webull client order id is at most %d characters", maxClientIDLen)
	}
	item := map[string]interface{}{
		"client_order_id": cid, "combo_type": "NORMAL", "symbol": market.ID, "instrument_type": "EQUITY",
		"market": mkt, "order_type": typ, "side": strings.ToUpper(side), "time_in_force": tif, "entrust_type": "QTY",
	}
	if tif == "GTD" {
		if opts.GoodTillDate <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "gtd orders need params %s (ms)", banexg.ParamGoodTillDate)
		}
		item["expire_date"] = time.UnixMilli(opts.GoodTillDate).In(market.Location()).Format(time.DateOnly)
	}
	if mkt == "US" {
		item["support_trading_session"] = sessionMap[opts.Session]
	} else if opts.Session != banexg.OrdSessionRegular {
		return nil, errs.NewMsg(errs.CodeNotSupport, "webull supports order sessions for US stocks only, got %q", opts.Session)
	}
	if cost := opts.Cost; cost > 0 {
		if typ != WbMarket || mkt != "US" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "webull cash amount orders must be US market orders")
		}
		item["entrust_type"], item["total_cash_amount"] = "AMOUNT", utils.FmtFloat(round8(cost))
	} else {
		if err = checkQty(market, typ, amount); err != nil {
			return nil, err
		}
		item["quantity"] = utils.FmtFloat(amount)
	}
	trigger := opts.TriggerPrice
	switch typ {
	case WbLimit, WbEnhancedLimit, WbAtAuctionLimit, WbOddLotLimit:
		err = setPrice(item, "limit_price", market, price)
	case WbStop:
		if trigger <= 0 {
			trigger = price // a plain stop order may carry its stop price as the order price
		}
		err = setPrice(item, "stop_price", market, trigger)
	case WbStopLimit:
		if err = setPrice(item, "stop_price", market, trigger); err == nil {
			err = setPrice(item, "limit_price", market, price)
		}
	case WbTrailingStop:
		err = setTrail(item, opts.CallbackRate, opts.TrailingDistance)
	}
	if err != nil {
		return nil, err
	}
	for k, v := range args { // pass-through fields
		item[k] = v
	}
	return item, nil
}

func setPrice(item map[string]interface{}, key string, m *banexg.Market, price float64) *errs.Error {
	if price <= 0 {
		return errs.NewMsg(errs.CodeParamRequired, "webull order needs %s (price / %s)", key, banexg.ParamTriggerPrice)
	}
	item[key] = utils.FmtFloat(roundPrice(m, price))
	return nil
}

// setTrail sets the trailing stop: percent (ParamCallbackRate, 1 = 1%) or amount (ParamTrailingDistance), exactly one.
// Webull takes the percentage as a ratio (0.01 = 1%).
func setTrail(item map[string]interface{}, percent, amount float64) *errs.Error {
	if (percent > 0) == (amount > 0) {
		return errs.NewMsg(errs.CodeParamRequired, "trailing stop needs exactly one of %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	if percent > 0 {
		item["trailing_type"], item["trailing_stop_step"] = "PERCENTAGE", utils.FmtFloat(round8(percent/100))
	} else {
		item["trailing_type"], item["trailing_stop_step"] = "AMOUNT", utils.FmtFloat(amount)
	}
	return nil
}

// orderArgs splits params into the request top level (account_id, account name) and the rest.
func (e *Webull) orderArgs(params map[string]interface{}) (top, rest map[string]interface{}, err *errs.Error) {
	rest = utils.SafeParams(params)
	top = map[string]interface{}{}
	if acc, ok := rest[banexg.ParamAccount]; ok {
		top[banexg.ParamAccount] = acc
		delete(rest, banexg.ParamAccount)
	}
	id, err := e.accountID(params)
	if err != nil {
		return nil, nil, err
	}
	top[ParamAccountID] = id
	delete(rest, ParamAccountID)
	return top, rest, nil
}

// CreateOrder places an order. The API only returns identifiers, so the result carries the submitted values with
// status open; the final status (the order may still end FAILED after the risk checks) comes from FetchOrder.
// Order IDs are the client_order_id (every Webull order endpoint is keyed by it); order_id is in Info.
func (e *Webull) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	top, args, err := e.orderArgs(params)
	if err != nil {
		return nil, err
	}
	item, err := e.orderItem(market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	top["new_orders"] = []interface{}{item}
	send.Mark(strOf(item["client_order_id"]))
	raw, err := e.RequestData("CreateOrder", MethodPostOrder, top)
	if err != nil {
		return nil, err
	}
	var ack OrderAck
	if err = utils.UnmarshalTo(raw, &ack); err != nil {
		return nil, err
	}
	od := &banexg.Order{
		ID: item["client_order_id"].(string), ClientOrderID: item["client_order_id"].(string), Symbol: market.Symbol,
		Timestamp: e.MilliSeconds(), Status: banexg.OdStatusOpen, Side: strings.ToLower(item["side"].(string)),
		Type: orderBaseType(item["order_type"].(string)), TimeInForce: item["time_in_force"].(string),
		Amount: utils.StrToFloat(strOf(item["quantity"])), Price: utils.StrToFloat(strOf(item["limit_price"])),
		StopPrice: utils.StrToFloat(strOf(item["stop_price"])), Info: banexg.InfoOf(map[string]interface{}{"order_id": ack.OrderID, "client_order_id": ack.ClientOrderID}),
	}
	od.Datetime = utils.ISO8601(od.Timestamp)
	od.Remaining, od.TriggerPrice = od.Amount, od.StopPrice
	return od, nil
}

func strOf(v interface{}) string {
	s, _ := v.(string)
	return s
}

// EditOrder replaces quantity and/or price of an open order (the order type cannot change). price is the new
// limit price, or the new stop price of a plain stop order; params[banexg.ParamTriggerPrice] sets the stop price
// of a stop limit order. id is the client_order_id.
func (e *Webull) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	_, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	top, args, err := e.orderArgs(params)
	if err != nil {
		return nil, err
	}
	item := map[string]interface{}{"client_order_id": orderId}
	if amount > 0 {
		if err = checkQty(market, "", amount); err != nil {
			return nil, err
		}
		item["quantity"] = utils.FmtFloat(amount)
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	if trigger := opts.TriggerPrice; trigger > 0 {
		item["stop_price"] = utils.FmtFloat(roundPrice(market, trigger))
	}
	if price > 0 {
		old, err := e.FetchOrder(symbol, orderId, top)
		if err != nil {
			return nil, err
		}
		switch old.Type {
		case banexg.OdTypeMarket, banexg.OdTypeTrailingStopMarket: // market types take no price
		case banexg.OdTypeStopMarket:
			if opts.TriggerPrice <= 0 {
				item["stop_price"] = utils.FmtFloat(roundPrice(market, price))
			}
		default:
			item["limit_price"] = utils.FmtFloat(roundPrice(market, price))
		}
	}
	if len(item) == 1 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "EditOrder needs a new amount or price")
	}
	top["modify_orders"] = []interface{}{item}
	if _, err = e.RequestData("EditOrder", MethodReplaceOrder, top); err != nil {
		return nil, err
	}
	return &banexg.Order{
		ID: orderId, ClientOrderID: orderId, Symbol: market.Symbol, Side: strings.ToLower(side), Status: banexg.OdStatusOpen,
		Amount: amount, Price: price, Timestamp: e.MilliSeconds(),
	}, nil
}

// CancelOrder requests the cancel; the order is canceling until a query confirms it. id is the client_order_id.
func (e *Webull) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	top, _, err := e.orderArgs(params)
	if err != nil {
		return nil, err
	}
	top["client_order_id"] = id
	if _, err = e.RequestData("CancelOrder", MethodCancelOrder, top); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, ClientOrderID: id, Symbol: symbol, Status: banexg.OdStatusCanceling}, nil
}

// FetchOrder queries an order by client_order_id (id), or by params[banexg.ParamClientOrderId] when id is empty.
func (e *Webull) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	if cid := utils.PopMapVal(args, banexg.ParamClientOrderId, ""); id == "" {
		id = cid
	}
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id (client_order_id) required")
	}
	args["client_order_id"] = id
	raw, err := e.RequestData("FetchOrder", MethodGetOrder, args)
	if err != nil {
		return nil, err
	}
	var group OrderGroup
	if err = utils.UnmarshalTo(raw, &group); err != nil {
		return nil, err
	}
	orders, err := e.parseGroups([]OrderGroup{group}, raw)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(orders, func(o *banexg.Order) bool { return o.ID == id }); i >= 0 {
		return orders[i], nil
	}
	if len(orders) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", id)
	}
	return orders[0], nil
}

func (e *Webull) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOpenOrders", MethodGetOpenOrders, symbol, since, limit, params)
}

// FetchOrders queries the order history by day (UTC dates). Without since the last 30 days are searched.
// params["until"] (ms) bounds the end.
func (e *Webull) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOrders", MethodGetOrderHist, symbol, since, limit, params)
}

func (e *Webull) listOrders(caller, method, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if method == MethodGetOrderHist {
		start := since
		if start <= 0 {
			start = e.MilliSeconds() - ordersWindow*24*3600*1000
		}
		args["start_time"] = time.UnixMilli(start).UTC().Format(time.DateOnly)
		if until > 0 {
			args["end_time"] = time.UnixMilli(until).UTC().Format(time.DateOnly)
		}
	}
	var res []*banexg.Order
	for {
		raw, err := e.RequestData(caller, method, args)
		if err != nil {
			return nil, err
		}
		var page OrderPage
		if err = utils.UnmarshalTo(raw, &page); err != nil {
			return nil, err
		}
		orders, err := e.parsePage(page)
		if err != nil {
			return nil, err
		}
		res = append(res, orders...)
		if page.PaginationKey == "" || len(page.Data) == 0 {
			break
		}
		args["pagination_key"] = page.PaginationKey
	}
	res = slices.DeleteFunc(res, func(o *banexg.Order) bool {
		return symbol != "" && o.Symbol != symbol || since > 0 && o.Timestamp < since || until > 0 && o.Timestamp > until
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

// parsePage flattens the combo groups of a page into orders.
func (e *Webull) parsePage(page OrderPage) ([]*banexg.Order, *errs.Error) {
	var res []*banexg.Order
	for _, row := range page.Data {
		var group OrderGroup
		if err := utils.UnmarshalTo(row, &group); err != nil {
			return nil, err
		}
		orders, err := e.parseGroups([]OrderGroup{group}, row)
		if err != nil {
			return nil, err
		}
		res = append(res, orders...)
	}
	return res, nil
}

// parseGroups parses the orders of groups; raw is the JSON of the first group, kept as Info.
func (e *Webull) parseGroups(groups []OrderGroup, raw []byte) ([]*banexg.Order, *errs.Error) {
	info := banexg.NewInfo(raw)
	var res []*banexg.Order
	for _, g := range groups {
		for i := range g.Orders {
			res = append(res, e.parseOrder(&g.Orders[i], info))
		}
	}
	return res, nil
}

func orderBaseType(wb string) string {
	if t, ok := baseTypeMap[wb]; ok {
		return t
	}
	return strings.ToLower(wb)
}

func (e *Webull) parseOrder(o *OrderItem, info *banexg.Info) *banexg.Order {
	ts := parseTime(o.PlaceTimeAt)
	status, ok := statusMap[o.Status]
	if !ok {
		status = strings.ToLower(o.Status)
	}
	amount, filled, avg := float64(o.TotalQuantity), float64(o.FilledQuantity), float64(o.FilledPrice)
	od := &banexg.Order{
		Info: info, ID: o.ClientOrderID, ClientOrderID: o.ClientOrderID,
		Datetime: utils.ISO8601(ts), Timestamp: ts, LastTradeTimestamp: parseTime(o.FilledTimeAt), LastUpdateTimestamp: parseTime(o.FilledTimeAt),
		Status: status, Symbol: e.SymbolByID(o.Symbol, ""), Type: orderBaseType(o.OrderType), TimeInForce: o.TimeInForce,
		Side: strings.ToLower(o.Side), Price: float64(o.LimitPrice), Average: avg, Amount: amount, Filled: filled,
		TriggerPrice: float64(o.StopPrice), StopPrice: float64(o.StopPrice), Cost: filled * avg,
	}
	if amount > 0 {
		od.Remaining = math.Max(amount-filled, 0)
	}
	return od
}
