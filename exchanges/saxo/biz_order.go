package saxo

import (
	"cmp"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// extendedHours reads an OrdSession* value: true when pre/post market is wanted. Saxo has no overnight-only session.
func extendedHours(session string) (bool, *errs.Error) {
	switch session {
	case banexg.OrdSessionRegular:
		return false, nil
	case banexg.OrdSessionExt, banexg.OrdSessionAll:
		return true, nil
	}
	return false, errs.NewMsg(errs.CodeNotSupport, "saxo does not support %s %q", banexg.ParamSession, session)
}

// orderBody builds the POST /trade/v2/orders body.
//   - limit: price. stop_market: trigger price in params[triggerPrice] (or price).
//   - stop_limit: trigger params[triggerPrice] (or stopLossPrice), limit price price.
//   - trailing_stop_market: initial stop params[triggerPrice], params[trailingDistance] (banexg.ParamTrailingDistance), params[trailingStep].
//
// Time in force: params[timeInForce] DAY | GTC | IOC | FOK | GTD (+ params[goodTillDate] ms); default is DefaultTif
// (DAY for stocks, ETFs and futures, GTC otherwise), and DAY for market orders. params[manualOrder] sets ManualOrder (default false = automated order),
// params[session] "ext" or "all" lets stocks fill in pre/post market (ExecuteAtTradingSession=All), params[clientOrderId] is ExternalReference
// (max 50 chars).
func (e *Saxo) orderBody(m *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	uic, at := uicOf(m)
	types, ok := odTypeIn[odType]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "saxo does not support order type %q", odType)
	}
	saxoType := types[1]
	if at == atFxSpot {
		saxoType = types[0]
	}
	amt, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if amt <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "order amount %v is below the precision of %s", amount, m.Symbol)
	}
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side %q", side)
	}
	// reduceOnly and postOnly do not exist: NotSupport
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdSession|
		banexg.OrdGTD|banexg.OrdTrailing)
	if err != nil {
		return nil, err
	}
	if opts.TakeProfitPrice != 0 || opts.CallbackRate != 0 || opts.ActivationPrice != 0 || opts.Trailing {
		return nil, errs.NewMsg(errs.CodeNotSupport, "saxo orders take no takeProfitPrice, callbackRate, activationPrice or trailing")
	}
	keys, err := e.keysOf(args)
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{"AccountKey": keys.account, "Uic": uic, "AssetType": at, "Amount": amt,
		"BuySell": strings.ToUpper(side[:1]) + side[1:], "OrderType": saxoType,
		"ManualOrder": utils.PopMapVal(args, ParamManualOrder, false)}
	trigger := cmp.Or(opts.TriggerPrice, opts.StopLossPrice)
	if trigger > 0 && (saxoType == otMarket || saxoType == otLimit) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s orders take no %s or %s", odType, banexg.ParamTriggerPrice, banexg.ParamStopLossPrice)
	}
	if saxoType != otTrailing && saxoType != otTrailingIfT && (opts.TrailingDistance != 0 || opts.TrailingStep != 0) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "trailing options need a %s order, got %s", banexg.OdTypeTrailingStopMarket, odType)
	}
	round := func(name string, v float64) (float64, *errs.Error) {
		if v <= 0 {
			return 0, errs.NewMsg(errs.CodeParamRequired, "%s needs a %s", odType, name)
		}
		return e.PrecPrice(m, v)
	}
	switch saxoType {
	case otLimit:
		if body["OrderPrice"], err = round("price", price); err != nil {
			return nil, err
		}
	case otStopLimit:
		if body["OrderPrice"], err = round("triggerPrice", trigger); err != nil {
			return nil, err
		}
		if body["StopLimitPrice"], err = round("price", price); err != nil {
			return nil, err
		}
	case otStop, otStopIfTraded:
		if trigger == 0 {
			trigger = price
		}
		if body["OrderPrice"], err = round("triggerPrice", trigger); err != nil {
			return nil, err
		}
	case otTrailing, otTrailingIfT:
		if body["OrderPrice"], err = round("triggerPrice", trigger); err != nil {
			return nil, err
		}
		dist, step := opts.TrailingDistance, opts.TrailingStep
		if dist <= 0 || step <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "trailing stop needs params %s and %s", banexg.ParamTrailingDistance, banexg.ParamTrailingStep)
		}
		body["TrailingStopDistanceToMarket"], body["TrailingStopStep"] = dist, step
	}
	tif := opts.TimeInForce
	if tif == "" {
		switch {
		case opts.GoodTillDate > 0:
			tif = banexg.TimeInForceGTD
		case saxoType == otMarket:
			tif = banexg.TimeInForceDay // market orders must be day orders
		default:
			tif = e.DefaultTif(m)
		}
	}
	dur, ok := tifToDuration[tif]
	if !ok {
		return nil, errs.NewMsg(banexg.TifCode(tif), "saxo does not support timeInForce %q", tif)
	}
	duration := map[string]interface{}{"DurationType": dur}
	if dur == "GoodTillDate" {
		until := opts.GoodTillDate
		if until <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "GTD orders need params[%s] (unix ms)", banexg.ParamGoodTillDate)
		}
		duration["ExpirationDateTime"] = time.UnixMilli(until).UTC().Format("2006-01-02T15:04:05")
		duration["ExpirationDateContainsTime"] = true
	}
	body["OrderDuration"] = duration
	if ext, err := extendedHours(opts.Session); err != nil {
		return nil, err
	} else if ext {
		body["ExecuteAtTradingSession"] = "All"
	}
	if ref := opts.ClientOrderID; ref != "" {
		if len(ref) > 50 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "clientOrderId is limited to 50 characters")
		}
		body["ExternalReference"] = ref
	}
	return body, nil
}

// orderRsp is the answer of placing, changing and cancelling orders.
type orderRsp struct {
	OrderId utils.Str `json:"OrderId"`
}

// callOrder sends a trading request (never retried) and returns the answer with its generic map.
func (e *Saxo) callOrder(caller, method string, params map[string]interface{}) (*orderRsp, *banexg.Info, *errs.Error) {
	raw, err := e.call(caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) == 0 {
		return &orderRsp{}, nil, nil
	}
	return utils.DecodeItem[orderRsp](raw)
}

// passThrough copies the keys consumed by Sign (x-request-id header, credential account) from args to the request.
func passThrough(dst, args map[string]interface{}) {
	for _, k := range []string{ParamRequestID, banexg.ParamAccount} {
		if v, ok := args[k]; ok {
			dst[k] = v
		}
	}
}

// CreateOrder places an order; see orderBody for the params. A market order is reported "open": its fill
// shows in FetchOrder / WatchMyTrades. TradeNotCompleted answers (HTTP 202) are CodeExecutionUnknown: look the
// order up by params[clientOrderId] before sending it again.
func (e *Saxo) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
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
	passThrough(body, args)
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	rsp, info, err := e.callOrder("CreateOrder", MethodPlaceOrder, body)
	if err != nil {
		return nil, err
	}
	if rsp.OrderId == "" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "saxo order answer has no OrderId")
	}
	ref, _ := body["ExternalReference"].(string)
	dur, _ := body["OrderDuration"].(map[string]interface{})
	amt, _ := body["Amount"].(float64)
	od := &banexg.Order{ID: string(rsp.OrderId), ClientOrderID: ref, Symbol: market.Symbol, Type: odType, Side: side,
		Amount: amt, Remaining: amt, Price: price, Status: banexg.OdStatusOpen, Timestamp: e.MilliSeconds(), Info: info}
	if trigger, ok := body["OrderPrice"].(float64); ok && body["OrderType"] != otLimit { // the stop level of stop type orders
		od.TriggerPrice, od.StopPrice = trigger, trigger
	}
	if d, ok := dur["DurationType"].(string); ok {
		od.TimeInForce = durationToTif[d]
	}
	return od, nil
}

// EditOrder changes amount and price of an open order (zero keeps the current value; params[triggerPrice]
// changes the trigger of stop orders). The other fields are taken from the open order, so it must still be working.
func (e *Saxo) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	manual := utils.PopMapVal(args, ParamManualOrder, false) // popped before the queries below forward args
	cur, err := e.fetchOpenOrder(orderId, args)
	if err != nil {
		return nil, err
	}
	keys, err := e.keysOf(args)
	if err != nil {
		return nil, err
	}
	if opts.TriggerPrice > 0 && (cur.OpenOrderType == otMarket || cur.OpenOrderType == otLimit) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s applies to stop orders, order %s is %s", banexg.ParamTriggerPrice, orderId, cur.OpenOrderType)
	}
	_, at := uicOf(market)
	duration := map[string]interface{}{"DurationType": cur.Duration.DurationType}
	if cur.Duration.ExpirationDateTime != "" {
		duration["ExpirationDateTime"] = cur.Duration.ExpirationDateTime
	}
	newAmt := float64(cur.Amount)
	body := map[string]interface{}{"AccountKey": keys.account, "OrderId": orderId, "AssetType": at,
		"OrderType": cur.OpenOrderType, "OrderPrice": float64(cur.Price), "OrderDuration": duration}
	if cur.OpenOrderType == otStopLimit {
		body["StopLimitPrice"] = float64(cur.StopLimitPrice)
	}
	if amount > 0 {
		if newAmt, err = e.PrecAmount(market, amount); err != nil {
			return nil, err
		}
	}
	body["Amount"] = newAmt
	if price > 0 {
		key := "OrderPrice"
		if cur.OpenOrderType == otStopLimit {
			key = "StopLimitPrice" // the limit price; the trigger changes through params[triggerPrice]
		}
		if body[key], err = e.PrecPrice(market, price); err != nil {
			return nil, err
		}
	}
	if trig := opts.TriggerPrice; trig > 0 {
		if body["OrderPrice"], err = e.PrecPrice(market, trig); err != nil {
			return nil, err
		}
	}
	if ref := cmp.Or(opts.ClientOrderID, cur.ExternalReference); ref != "" {
		body["ExternalReference"] = ref
	}
	body["ManualOrder"] = manual
	passThrough(body, args)
	rsp, info, err := e.callOrder("EditOrder", MethodPatchOrder, body)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(cur, info)
	if rsp.OrderId != "" {
		od.ID = string(rsp.OrderId)
	}
	od.Amount, od.Remaining = newAmt, math.Max(newAmt-od.Filled, 0)
	if price > 0 {
		od.Price = price
	}
	return od, nil
}

// CancelOrder cancels an open order of the account.
func (e *Saxo) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	keys, err := e.keysOf(args)
	if err != nil {
		return nil, err
	}
	q := map[string]interface{}{"OrderIds": id, "AccountKey": keys.account}
	passThrough(q, args)
	_, info, err := e.callOrder("CancelOrder", MethodCancelOrder, q)
	if err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceled, LastUpdateTimestamp: e.MilliSeconds(), Info: info}, nil
}

// orderStatus maps the Saxo status (open order, order activity or event) to a banexg status.
func orderStatus(o *OrderRaw) string {
	if o.SubStatus == "Rejected" {
		return banexg.OdStatusRejected
	}
	switch o.Status {
	case "Cancelled":
		return banexg.OdStatusCanceled
	case "Expired", "DoneForDay":
		return banexg.OdStatusExpired
	case "FinalFill", "Filled":
		return banexg.OdStatusFilled
	case "Fill":
		return banexg.OdStatusPartFilled
	}
	if o.FilledAmount > 0 {
		return banexg.OdStatusPartFilled
	}
	return banexg.OdStatusOpen
}

// parseOrder converts an open order, an order activity or an ENS order event to an order.
func (e *Saxo) parseOrder(o *OrderRaw, info *banexg.Info) *banexg.Order {
	typ := o.OpenOrderType
	if typ == "" {
		typ = o.OrderType
	}
	od := &banexg.Order{
		Info: info, ID: string(o.OrderId), ClientOrderID: o.ExternalReference, Symbol: e.symbolOf(o.Uic, o.AssetType),
		Type: odTypeOut[typ], Side: strings.ToLower(o.BuySell), Amount: float64(o.Amount), Filled: float64(o.FilledAmount),
		Average: float64(o.AveragePrice), TimeInForce: durationToTif[o.Duration.DurationType], Status: orderStatus(o),
		Timestamp: utils.ParseTimeMs(o.OrderTime), Price: float64(o.Price),
	}
	if o.Duration.DurationType == "GoodTillDate" {
		exp := o.Duration.ExpirationDateTime
		if !strings.HasSuffix(exp, "Z") { // times are UTC; the ones this adapter sends have no zone suffix
			exp += "Z"
		}
		od.ExpireTime = utils.ParseTimeMs(exp)
	}
	if od.Timestamp == 0 {
		od.Timestamp = utils.ParseTimeMs(o.ActivityTime)
	}
	od.LastUpdateTimestamp = max(utils.ParseTimeMs(o.ActivityTime), od.Timestamp)
	switch typ {
	case otStopLimit:
		od.TriggerPrice, od.StopPrice, od.Price = float64(o.Price), float64(o.Price), float64(o.StopLimitPrice)
	case otStop, otStopIfTraded, otTrailing, otTrailingIfT:
		od.TriggerPrice, od.StopPrice, od.Price = float64(o.Price), float64(o.Price), 0
	}
	if od.Status == banexg.OdStatusFilled && od.Filled == 0 {
		od.Filled = od.Amount
	}
	od.Remaining = math.Max(od.Amount-od.Filled, 0)
	if od.Average > 0 {
		od.Cost = od.Average * od.Filled
	}
	if od.Timestamp > 0 {
		od.Datetime = time.UnixMilli(od.Timestamp).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return od
}

func decodeOrders(rows []json.RawMessage) ([]*OrderRaw, []*banexg.Info, *errs.Error) {
	return utils.DecodeRows[OrderRaw](rows)
}

// openOrders lists the open (working and parked) orders of the account.
func (e *Saxo) openOrders(caller string, args map[string]interface{}) ([]*OrderRaw, []*banexg.Info, *errs.Error) {
	q := utils.SafeParams(args)
	q["FieldGroups"], q["Status"] = "DisplayAndFormat", "All"
	rows, err := e.pages(caller, MethodOrdersMe, q, 1000)
	if err != nil {
		return nil, nil, err
	}
	return decodeOrders(rows)
}

// fetchOpenOrder reads one open order; CodeOrderNotFound when it is not working any more.
func (e *Saxo) fetchOpenOrder(id string, args map[string]interface{}) (*OrderRaw, *errs.Error) {
	orders, _, err := e.openOrders("fetchOpenOrder", args)
	if err != nil {
		return nil, err
	}
	for _, o := range orders {
		if string(o.OrderId) == id {
			return o, nil
		}
	}
	return nil, errs.NewMsg(errs.CodeOrderNotFound, "saxo order %s is not open", id)
}

// activities reads order activities (cs/v1/audit/orderactivities), following __next pages.
func (e *Saxo) activities(caller string, args map[string]interface{}) ([]*OrderRaw, []*banexg.Info, *errs.Error) {
	keys, err := e.keysOf(args)
	if err != nil {
		return nil, nil, err
	}
	q := utils.SafeParams(args)
	q["ClientKey"], q["AccountKey"], q["FieldGroups"] = keys.client, keys.account, "DisplayAndFormat"
	rows, err := e.pages(caller, MethodActivities, q, 1000)
	if err != nil {
		return nil, nil, err
	}
	return decodeOrders(rows)
}

// FetchOrder returns an open order, or else its last activity (filled / cancelled / expired / rejected).
// The audit trail does not document fill prices: Average of finished orders can be 0.
func (e *Saxo) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	items, infos, err := e.openOrders("FetchOrder", args)
	if err != nil {
		return nil, err
	}
	for i, o := range items {
		if string(o.OrderId) == id {
			return e.parseOrder(o, infos[i]), nil
		}
	}
	q := utils.SafeParams(args)
	q["OrderId"], q["EntryType"] = id, "Last"
	acts, infos, err := e.activities("FetchOrder", q)
	if err != nil {
		return nil, err
	}
	for i, o := range acts {
		if string(o.OrderId) == id {
			return e.parseOrder(o, infos[i]), nil
		}
	}
	return nil, errs.NewMsg(errs.CodeOrderNotFound, "saxo order %s not found", id)
}

func sortOrders(res []*banexg.Order) {
	sort.SliceStable(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
}

// FetchOrders returns the latest state of the orders of a symbol since `since` (default 7 days back),
// ascending. params[until] limits the end and then returns every state change instead of the last one.
func (e *Saxo) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if since <= 0 {
		since = e.MilliSeconds() - 7*24*3600*1000
	}
	q := utils.SafeParams(args)
	q["FromDateTime"], q["EntryType"] = time.UnixMilli(since).UTC().Format("2006-01-02T15:04:05Z"), "Last"
	if until := utils.PopMapVal(q, banexg.ParamUntil, int64(0)); until > 0 {
		q["EntryType"], q["ToDateTime"] = "All", time.UnixMilli(until).UTC().Format("2006-01-02T15:04:05Z")
	}
	acts, infos, err := e.activities("FetchOrders", q)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, o := range acts {
		if od := e.parseOrder(o, infos[i]); od.Symbol == market.Symbol {
			res = append(res, od)
		}
	}
	sortOrders(res)
	if limit > 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

// FetchOpenOrders lists the open orders of one symbol or of all.
func (e *Saxo) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	items, infos, err := e.openOrders("FetchOpenOrders", args)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, o := range items {
		od := e.parseOrder(o, infos[i])
		if symbol != "" && od.Symbol != symbol || od.Timestamp < since {
			continue
		}
		res = append(res, od)
	}
	sortOrders(res)
	if limit > 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
