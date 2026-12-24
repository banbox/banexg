package pacifica

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// isUUID reports whether s has the form of a full UUID, the format of client order ids.
func isUUID(s string) bool { return uuidRe.MatchString(s) }

// numText renders a numeric request parameter (number or string) as plain decimal text.
func numText(v interface{}) (string, bool) {
	switch x := v.(type) {
	case string:
		_, err := strconv.ParseFloat(x, 64)
		return x, err == nil
	case float64:
		return utils.FmtFloat(x), true
	case int:
		return strconv.Itoa(x), true
	case int64:
		return itoa(x), true
	}
	return "", false
}

// orderRequest is a prepared create order call.
type orderRequest struct {
	method  string
	payload map[string]interface{}
	order   *banexg.Order // what the order looks like once accepted
}

// buildOrder converts a unified order request to the wire payload. Params: ParamReduceOnly, ParamClientOrderId
// (a full UUID), ParamTimeInForce (GTC/IOC/PO/TOB), ParamPostOnly, ParamGoodTillDate, ParamSlippage (market
// orders, ratio), ParamTriggerPrice for stop orders (odType stop_market/stop_limit), ParamTriggerBy, and ParamTakeProfitPrice / ParamStopLossPrice attached to other orders.
func (e *Pacifica) buildOrder(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (*orderRequest, *errs.Error) {
	if odType != banexg.OdTypeMarket && odType != banexg.OdTypeLimit && !banexg.IsTriggerOrder(odType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "unsupported order type: %q", odType)
	}
	wireSide, err := sideToWire(side)
	if err != nil {
		return nil, err
	}
	if amount, err = e.PrecAmount(market, amount); err != nil {
		return nil, err
	}
	if amount <= 0 {
		return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount is below the lot size of %s", market.Symbol)
	}
	// the stop order endpoint has no take profit flag and its trigger direction is undocumented
	if banexg.IsTakeProfitOrder(odType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "pacifica has no %s orders; attach %s to a market or limit order", odType, banexg.ParamTakeProfitPrice)
	}
	if err = banexg.RejectRenamed(args, "slippagePercent", banexg.ParamSlippage, "triggerPriceType", banexg.ParamTriggerBy,
		"orderExpiry", banexg.ParamGoodTillDate); err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTifDefault|banexg.OrdPostOnly|banexg.OrdReduceOnly|banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdTriggerBy|banexg.OrdSlippage|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	reduceOnly, cloid := opts.ReduceOnly, opts.ClientOrderID
	if cloid != "" && !isUUID(cloid) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "client order id must be a full UUID, got %q", cloid)
	}
	if market.Spot && reduceOnly {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "reduceOnly is not supported for spot orders")
	}
	payload := map[string]interface{}{"symbol": market.ID, "side": wireSide, "amount": utils.FmtFloat(amount), "reduce_only": reduceOnly}
	if cloid != "" {
		payload["client_order_id"] = cloid
	}
	now := e.MilliSeconds()
	od := &banexg.Order{ClientOrderID: cloid, Symbol: market.Symbol, Side: side, Amount: amount, Remaining: amount, ReduceOnly: reduceOnly, PositionSide: banexg.PosSideBoth,
		Status: banexg.OdStatusOpen, Timestamp: now, LastUpdateTimestamp: now}
	trigType, ok := triggerPrices[opts.TriggerBy]
	if !ok && opts.TriggerBy != "" {
		return nil, errs.NewMsg(errs.CodeNotSupport, "pacifica triggers on last, mark or mid, not %q", opts.TriggerBy)
	}
	tp, sl, trigger := opts.TakeProfitPrice, opts.StopLossPrice, opts.TriggerPrice
	if opts.PostOnly && odType != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly only applies to resting limit orders")
	}
	if banexg.IsTriggerOrder(odType) {
		if trigger, _, err = opts.OneTrigger(odType); err != nil {
			return nil, err
		}
		return e.buildTrigger(market, odType, payload, od, price, trigger, trigType)
	}
	if trigger > 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_* order type, got %s", banexg.ParamTriggerPrice, odType)
	}
	if (tp > 0 || sl > 0) && market.Spot {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "take profit / stop loss are not supported for spot orders")
	}
	for key, px := range map[string]float64{"take_profit": tp, "stop_loss": sl} {
		if px <= 0 {
			continue
		}
		px, err := e.PrecPrice(market, px)
		if err != nil {
			return nil, err
		}
		leg := map[string]interface{}{"stop_price": utils.FmtFloat(px)}
		if trigType != "" {
			leg["trigger_price_type"] = trigType
		}
		payload[key] = leg
	}
	od.TakeProfitPrice, od.StopLossPrice = tp, sl
	if odType == banexg.OdTypeMarket {
		slippage := defSlippage
		if opts.Slippage > 0 {
			slippage = utils.FmtFloat(utils.RoundTo(opts.Slippage*100, 8))
		}
		payload["slippage_percent"] = slippage
		od.Type = banexg.OdTypeMarket
		return &orderRequest{method: MethodCreateMarket, payload: payload, order: od}, nil
	}
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price required for %s order", odType)
	}
	if price, err = e.PrecPrice(market, price); err != nil {
		return nil, err
	}
	tif, ok := tifMap[opts.TimeInForce]
	if !ok {
		return nil, errs.NewMsg(banexg.TifCode(opts.TimeInForce), "unsupported time in force, expect GTC/IOC/PO/TOB")
	}
	if opts.PostOnly {
		tif = tifALO
	}
	payload["price"], payload["tif"] = utils.FmtFloat(price), tif
	if exp := opts.GoodTillDate; exp > 0 && tif != tifIOC {
		payload["order_expiry"] = exp
	}
	od.Type, od.Price, od.TimeInForce, od.PostOnly = banexg.OdTypeLimit, price, tif, tif == tifALO
	return &orderRequest{method: MethodCreateOrder, payload: payload, order: od}, nil
}

// buildTrigger prepares POST /orders/stop/create: the trigger fields live in the nested stop_order object.
func (e *Pacifica) buildTrigger(market *banexg.Market, odType string, payload map[string]interface{}, od *banexg.Order,
	price, trigger float64, trigType string) (*orderRequest, *errs.Error) {
	trigger, err := e.PrecPrice(market, trigger)
	if err != nil {
		return nil, err
	}
	stop := map[string]interface{}{"stop_price": utils.FmtFloat(trigger), "amount": payload["amount"]}
	delete(payload, "amount")
	if cloid, ok := payload["client_order_id"]; ok { // the id belongs to the stop order
		stop["client_order_id"] = cloid
		delete(payload, "client_order_id")
	}
	if trigType != "" {
		stop["trigger_price_type"] = trigType
	}
	od.Type, od.TriggerPrice = banexg.OdTypeStopMarket, trigger
	if strings.HasSuffix(odType, "_limit") {
		if price <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "price required for %s order", odType)
		}
		if price, err = e.PrecPrice(market, price); err != nil {
			return nil, err
		}
		stop["limit_price"] = utils.FmtFloat(price)
		od.Type, od.Price = banexg.OdTypeStopLimit, price
	}
	od.StopLossPrice = trigger
	payload["stop_order"] = stop
	return &orderRequest{method: MethodCreateStop, payload: payload, order: od}, nil
}

// orderIDOf reads the order id of a create/edit response (top level or under data).
func orderIDOf(env *envelope) string {
	if env.OrderID != "" {
		return string(env.OrderID)
	}
	var d struct {
		OrderID utils.Str `json:"order_id"`
	}
	_ = utils.UnmarshalTo(env.Data, &d)
	return string(d.OrderID)
}

// CreateOrder places a limit, market or stop order. The answer only carries the order id: the order is returned
// as open and unfilled (market orders fill shortly after; follow them with WatchMyTrades or FetchOrder).
func (e *Pacifica) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	req, err := e.buildOrder(market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	send.Mark(req.order.ClientOrderID)
	env, err := e.postAction(req.method, args, req.payload)
	if err != nil {
		return nil, err
	}
	req.order.ID = orderIDOf(env)
	return req.order, nil
}

// orderRef sets the order_id (integer) or client_order_id (UUID) field of a payload.
func orderRef(payload map[string]interface{}, id, cloid string) *errs.Error {
	if id == "" && isUUID(cloid) {
		payload["client_order_id"] = cloid
		return nil
	}
	if isUUID(id) {
		payload["client_order_id"] = id
		return nil
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return errs.NewMsg(errs.CodeParamInvalid, "order id must be an integer or a client UUID, got %q", id)
	}
	payload["order_id"] = n
	return nil
}

// CancelOrder cancels by order id, or by client order id when id is a UUID (or empty with ParamClientOrderId).
// Stop orders need params[banexg.ParamAlgoOrder] = true (they use another endpoint).
func (e *Pacifica) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	payload := map[string]interface{}{"symbol": market.ID}
	if err = orderRef(payload, id, utils.PopMapVal(args, banexg.ParamClientOrderId, "")); err != nil {
		return nil, err
	}
	method := MethodCancelOrder
	if utils.PopMapVal(args, banexg.ParamAlgoOrder, false) {
		method = MethodCancelStop
	}
	if _, err = e.postAction(method, args, payload); err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	od := &banexg.Order{ID: id, Symbol: market.Symbol, Status: banexg.OdStatusCanceled, Timestamp: now, LastUpdateTimestamp: now}
	if v, ok := payload["client_order_id"].(string); ok {
		od.ClientOrderID, od.ID = v, ""
	}
	return od, nil
}

// EditOrder changes the price (required) and optionally the amount of a resting limit order. A non-positive amount
// keeps the current size.
func (e *Pacifica) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price required to edit an order")
	}
	if price, err = e.PrecPrice(market, price); err != nil {
		return nil, err
	}
	payload := map[string]interface{}{"symbol": market.ID, "price": utils.FmtFloat(price)}
	if amount > 0 {
		if amount, err = e.PrecAmount(market, amount); err != nil {
			return nil, err
		}
		payload["amount"] = utils.FmtFloat(amount)
	}
	if err = orderRef(payload, orderId, utils.PopMapVal(args, banexg.ParamClientOrderId, "")); err != nil {
		return nil, err
	}
	env, err := e.postAction(MethodEditOrder, args, payload)
	if err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	od := &banexg.Order{ID: orderIDOf(env), Symbol: market.Symbol, Side: side, Type: banexg.OdTypeLimit, Price: price, Amount: amount,
		PositionSide: banexg.PosSideBoth, Status: banexg.OdStatusOpen, Timestamp: now, LastUpdateTimestamp: now}
	if od.ID == "" {
		od.ID = orderId
	}
	return od, nil
}

// orderTypes maps the order_type values to unified order types.
var orderTypes = map[string]string{
	"limit": banexg.OdTypeLimit, "market": banexg.OdTypeMarket,
	"stop_limit": banexg.OdTypeStopLimit, "stop_market": banexg.OdTypeStopMarket,
	"stop_loss_limit": banexg.OdTypeStopLimit, "stop_loss_market": banexg.OdTypeStopMarket,
	"take_profit_limit": banexg.OdTypeTakeProfitLimit, "take_profit_market": banexg.OdTypeTakeProfitMarket,
}

// mapStatus maps order_status (and the cancel reason) to the unified status.
func mapStatus(status, reason string) string {
	switch status {
	case "open":
		return banexg.OdStatusOpen
	case "partially_filled":
		return banexg.OdStatusPartFilled
	case "filled":
		return banexg.OdStatusFilled
	case "rejected":
		return banexg.OdStatusRejected
	case "cancelled":
		if reason == "expired" {
			return banexg.OdStatusExpired
		}
	}
	return banexg.OdStatusCanceled
}

// finishOrder completes the fields shared by all order parsers: remaining amount of live orders, the default
// type, and the trigger / take profit / stop loss prices.
func finishOrder(od *banexg.Order, wireType string, stop float64) *banexg.Order {
	if od.Status == banexg.OdStatusOpen || od.Status == banexg.OdStatusPartFilled {
		od.Remaining = math.Max(utils.RoundTo(od.Amount-od.Filled, 8), 0)
	}
	if od.Type == "" {
		od.Type = banexg.OdTypeLimit
	}
	od.PositionSide = banexg.PosSideBoth
	if stop > 0 {
		od.TriggerPrice = stop
		switch {
		case strings.HasPrefix(wireType, "take_profit"):
			od.TakeProfitPrice = stop
		case strings.HasPrefix(wireType, "stop_loss"), strings.HasPrefix(wireType, "stop"):
			od.StopLossPrice = stop
		}
	}
	return od
}

func (e *Pacifica) parseOpenOrder(r *openOrder) *banexg.Order {
	od := &banexg.Order{
		ID: string(r.OrderID), ClientOrderID: string(r.ClientOrderID), Symbol: e.SymbolByID(r.Symbol, ""), Side: sideFromWire(r.Side),
		Type: orderTypes[r.OrderType], Price: float64(r.Price), Amount: float64(r.InitialAmount), Filled: float64(r.FilledAmount),
		ReduceOnly: r.ReduceOnly, Timestamp: r.CreatedAt, LastUpdateTimestamp: r.UpdatedAt, Status: banexg.OdStatusOpen,
	}
	if od.Filled > 0 {
		od.Status = banexg.OdStatusPartFilled
	}
	return finishOrder(od, r.OrderType, float64(r.StopPrice))
}

func (e *Pacifica) parseHistOrder(r *histOrder) *banexg.Order {
	filled, avg := float64(r.FilledAmount), float64(r.AveragePrice)
	od := &banexg.Order{
		ID: string(r.OrderID), ClientOrderID: string(r.ClientOrderID), Symbol: e.SymbolByID(r.Symbol, ""), Side: sideFromWire(r.Side),
		Type: orderTypes[r.OrderType], Price: float64(r.InitialPrice), Average: avg, Amount: float64(r.Amount), Filled: filled,
		Cost: filled * avg, ReduceOnly: r.ReduceOnly, Timestamp: r.CreatedAt, LastUpdateTimestamp: r.UpdatedAt,
		Status: mapStatus(r.OrderStatus, string(r.Reason)),
	}
	return finishOrder(od, r.OrderType, float64(r.StopPrice))
}

func filterOrders(orders []*banexg.Order, symbol string, since int64) []*banexg.Order {
	res := orders[:0]
	for _, o := range orders {
		if (symbol == "" || o.Symbol == symbol) && (since <= 0 || o.Timestamp >= since) {
			res = append(res, o)
		}
	}
	return res
}

// FetchOpenOrders returns the resting orders including stop orders (GET /orders lists both).
func (e *Pacifica) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, _, err := getList[openOrder](e, "FetchOpenOrders", MethodGetOpenOrders, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	orders := make([]*banexg.Order, len(rows))
	for i, r := range rows {
		orders[i] = e.parseOpenOrder(r)
	}
	orders = filterOrders(orders, symbol, since)
	if limit > 0 && len(orders) > limit {
		orders = orders[:limit]
	}
	return orders, nil
}

// FetchOrders reads the order history (newest first on the wire, returned ascending). The endpoint has no symbol or
// time filter, so those are applied while paging. since <= 0 returns the latest limit orders of the symbol.
func (e *Pacifica) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var id string
	if symbol != "" {
		_, m, err := e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, err
		}
		id, symbol = m.ID, m.Symbol
	}
	matched := 0
	rows, err := pages[histOrder](e, "FetchOrders", MethodGetOrderHistory, banexg.AccParams(args), 0, func(r *histOrder) bool {
		if since > 0 && r.CreatedAt < since {
			return true
		}
		if id == "" || r.Symbol == id {
			matched++
		}
		return since <= 0 && limit > 0 && matched > limit
	})
	if err != nil {
		return nil, err
	}
	orders := make([]*banexg.Order, len(rows))
	for i, r := range rows {
		orders[len(rows)-1-i] = e.parseHistOrder(r) // oldest first
	}
	orders = filterOrders(orders, symbol, 0)
	if limit > 0 && len(orders) > limit {
		if since > 0 {
			orders = orders[:limit]
		} else {
			orders = orders[len(orders)-limit:]
		}
	}
	return orders, nil
}

// FetchOrder reads one order by id (history_by_id events) or by client order id: open orders are searched first,
// then the latest history orders. The average price and fee are completed from the account's fills.
func (e *Pacifica) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	cloid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id == "" || isUUID(id) {
		if cloid == "" {
			cloid = id
		}
		return e.fetchByClientID(symbol, cloid, args)
	}
	events, _, err := getList[orderEvent](e, "FetchOrder", MethodGetOrderById, map[string]interface{}{"order_id": id})
	if err != nil {
		return nil, err
	}
	od := e.orderFromEvents(events)
	if od == nil {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", id)
	}
	e.completeFills(od, args)
	return od, nil
}

// orderFromEvents folds the event log of an order: the newest event has the state, the first one the limit price
// and the creation time.
func (e *Pacifica) orderFromEvents(events []*orderEvent) *banexg.Order {
	if len(events) == 0 {
		return nil
	}
	first, last := events[0], events[0]
	for _, ev := range events {
		if ev.HistoryID < first.HistoryID {
			first = ev
		}
		if ev.HistoryID > last.HistoryID {
			last = ev
		}
	}
	od := &banexg.Order{
		ID: string(last.OrderID), ClientOrderID: string(last.ClientOrderID), Symbol: e.SymbolByID(last.Symbol, ""), Side: sideFromWire(last.Side),
		Type: orderTypes[last.OrderType], Price: float64(first.Price), Amount: float64(last.InitialAmount), Filled: float64(last.FilledAmount),
		ReduceOnly: last.ReduceOnly, Timestamp: first.CreatedAt, LastUpdateTimestamp: last.CreatedAt,
		Status: mapStatus(last.OrderStatus, last.EventType),
	}
	return finishOrder(od, last.OrderType, float64(last.StopPrice))
}

// completeFills sets average price, cost, fee and last trade time of a filled order from the account's fills
// (best effort: the order is returned without them when the lookup fails).
func (e *Pacifica) completeFills(od *banexg.Order, args map[string]interface{}) {
	if od.Filled <= 0 {
		return
	}
	rows, _, err := e.fetchFills("FetchOrder", od.Symbol, od.Timestamp, 0, args)
	if err != nil {
		return
	}
	var sz, cost, fee float64
	for _, r := range rows {
		if string(r.OrderID) != od.ID {
			continue
		}
		a := float64(r.Amount)
		sz, cost, fee = sz+a, cost+a*float64(r.Price), fee+float64(r.Fee)
		od.LastTradeTimestamp = max(od.LastTradeTimestamp, r.CreatedAt)
	}
	if sz > 0 {
		od.Average, od.Cost = cost/sz, cost
		od.Fee = &banexg.Fee{Currency: usdc, Cost: fee}
	}
}

func (e *Pacifica) fetchByClientID(symbol, cloid string, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	if !isUUID(cloid) {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or client order id (UUID) required")
	}
	open, err := e.FetchOpenOrders(symbol, 0, 0, args)
	if err != nil {
		return nil, err
	}
	for _, o := range open {
		if o.ClientOrderID == cloid {
			return o, nil
		}
	}
	rows, err := pages[histOrder](e, "FetchOrder", MethodGetOrderHistory, banexg.AccParams(args), 3*pageLimit, nil)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if string(r.ClientOrderID) == cloid {
			od := e.parseHistOrder(r)
			e.completeFills(od, args)
			return od, nil
		}
	}
	return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", cloid)
}

// BuildClientOrderID builds a UUID (the only client order id format of Pacifica) laid over a version 4 / variant 1
// template: 8 hex namespace hash, 12 hex order id (48 bits), 8 hex random, and 2 hex padding.
func (*Pacifica) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	var rnd uint32
	if randomize {
		rnd = rand.Uint32()
	}
	payload := fmt.Sprintf("%08x%012x%08x00", banexg.NamespaceHash32(namespace), uint64(orderID)&0xffffffffffff, rnd)
	s := payload[:12] + "4" + payload[12:15] + "8" + payload[15:]
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

// ParseClientOrderID returns the orderID encoded by BuildClientOrderID, or 0 when the namespace differs.
func (*Pacifica) ParseClientOrderID(botName, clientID string) int64 {
	if !isUUID(clientID) {
		return 0
	}
	s := strings.ReplaceAll(clientID, "-", "")
	payload := s[:12] + s[13:16] + s[17:]
	ns, err := strconv.ParseUint(payload[:8], 16, 32)
	if err != nil || uint32(ns) != banexg.NamespaceHash32(botName) {
		return 0
	}
	id, err := strconv.ParseInt(payload[8:20], 16, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}
