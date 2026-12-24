package longbridge

import (
	"cmp"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Order types that need a submitted price.
var priced = map[string]bool{"LO": true, "ELO": true, "ALO": true, "ODD": true, "LIT": true}

// orderTypeOut maps a Longbridge order type to a banexg type; special types keep their lower-cased code.
func orderTypeOut(code string) string {
	switch code {
	case "LO", "ELO", "ALO", "SLO", "ODD":
		return banexg.OdTypeLimit
	case "MO", "AO":
		return banexg.OdTypeMarket
	}
	return strings.ToLower(code)
}

func parseOrder(raw json.RawMessage) (*banexg.Order, *errs.Error) {
	var o Order
	if err := utils.UnmarshalTo(raw, &o); err != nil {
		return nil, err
	}
	info := banexg.NewInfo(raw)
	return orderFrom(&o, info), nil
}

func orderFrom(o *Order, info *banexg.Info) *banexg.Order {
	status, ok := statusMap[o.Status]
	if !ok {
		status = banexg.OdStatusOpen
	}
	filled, avg := float64(o.ExecutedQuantity), float64(o.ExecutedPrice)
	od := &banexg.Order{
		Info: info, ID: o.OrderID, Symbol: toStd(o.Symbol), Status: status, Type: orderTypeOut(o.OrderType),
		Side: strings.ToLower(o.Side), Price: o.price(), Amount: o.qty(), Filled: filled, Average: avg,
		Remaining: o.qty() - filled, Cost: filled * avg, TriggerPrice: float64(o.TriggerPrice),
		TimeInForce: strings.ToUpper(o.TimeInForce), Timestamp: int64(o.SubmittedAt) * 1000,
		LastUpdateTimestamp: int64(o.UpdatedAt) * 1000,
	}
	od.Session = sessionOut(o.OutsideRth)
	if o.ExpireDate != "" {
		if d, err := time.ParseInLocation(time.DateOnly, o.ExpireDate, marketLoc(marketOf(o.Symbol))); err == nil {
			od.ExpireTime = d.AddDate(0, 0, 1).UnixMilli() // a GTD order lasts through its expire_date
		}
	}
	if filled > 0 {
		od.LastTradeTimestamp = od.LastUpdateTimestamp
	}
	return od
}

func (e *Longbridge) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args := utils.SafeParams(params)
	market, err := e.loadMarket(symbol, args)
	if err != nil {
		return nil, err
	}
	body, err := e.orderBody(market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	raw, err := e.request(MethodTradeSubmit, body)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		OrderID string `json:"order_id"`
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	return &banexg.Order{
		ID: rsp.OrderID, ClientOrderID: utils.GetMapVal(body, "client_request_id", ""), Symbol: market.Symbol,
		Type: odType, Side: strings.ToLower(side), Price: price, Amount: amount, Remaining: amount,
		Status: banexg.OdStatusOpen, Timestamp: now, LastUpdateTimestamp: now,
	}, nil
}

// qtyStr validates amount against the lot size (odd lots need orderType ODD) and formats it.
func (e *Longbridge) qtyStr(market *banexg.Market, lbType string, amount float64) (string, *errs.Error) {
	if amount <= 0 {
		return "", errs.NewMsg(errs.CodeParamRequired, "amount must be positive")
	}
	if lbType != "ODD" && marketOf(market.ID) != "US" && market.CheckBoardLot(amount) != nil {
		return "", errs.NewMsg(errs.CodePrecisionViolation, "amount %v is not a multiple of lot size %v (use params orderType=ODD for odd lots)", amount, market.BoardLot())
	}
	return fmtNum(amount), nil
}

// orderOpts are the standard CreateOrder options of Longbridge stock orders.
const orderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdTrigger | banexg.OrdSession | banexg.OrdGTD | banexg.OrdTrailing | banexg.OrdComment

// setCondFields copies the conditional order fields: TrailingDistance is the TSLPAMT amount, CallbackRate the TSLPPCT
// percent, the rest are Longbridge params.
func setCondFields(body, args map[string]interface{}, opts *banexg.OrderOpts) {
	for field, v := range map[string]float64{
		"trailing_amount": opts.TrailingDistance, "trailing_percent": opts.CallbackRate,
		"limit_offset": utils.PopMapVal(args, ParamLimitOffset, 0.0), "monitor_price": utils.PopMapVal(args, ParamMonitorPrice, 0.0),
	} {
		if v != 0 {
			body[field] = fmtNum(v)
		}
	}
	for key, field := range map[string]string{ParamTriggerCount: "trigger_count", ParamLimitDepthLevel: "limit_depth_level"} {
		if v, ok := args[key]; ok {
			body[field] = v
		}
	}
	if opts.Comment != "" {
		body["remark"] = opts.Comment
	}
}

// rejectRemark fails on the removed params["remark"] instead of dropping it.
func rejectRemark(args map[string]interface{}) *errs.Error {
	if _, ok := args["remark"]; ok {
		return errs.NewMsg(errs.CodeParamInvalid, "params[remark] is now params[%s]", banexg.ParamComment)
	}
	return nil
}

// onlyAmountTrail rejects the trailing options Longbridge has no field for.
func onlyAmountTrail(o *banexg.OrderOpts) *errs.Error {
	if o.TrailingStep != 0 || o.Trailing || o.ActivationPrice != 0 {
		return errs.NewMsg(errs.CodeNotSupport, "longbridge trailing orders only take %s or %s", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	return nil
}

// outsideRth maps the OrdSession* value to outside_rth; the regular session is the default and sends nothing.
func outsideRth(session string) (string, *errs.Error) {
	switch session {
	case banexg.OrdSessionRegular:
		return "", nil
	case banexg.OrdSessionExt:
		return "ANY_TIME", nil
	case banexg.OrdSessionNight:
		return "OVERNIGHT", nil
	}
	return "", errs.NewMsg(errs.CodeNotSupport, "longbridge supports session %q, %q and %q, got %q", banexg.OrdSessionRegular, banexg.OrdSessionExt, banexg.OrdSessionNight, session)
}

// sessionOut maps outside_rth of a response to OrdSession*.
func sessionOut(rth string) string {
	switch rth {
	case "ANY_TIME":
		return banexg.OrdSessionExt
	case "OVERNIGHT":
		return banexg.OrdSessionNight
	}
	return banexg.OrdSessionRegular
}

// orderBody builds the submit-order JSON; market specific order types and flags come from params.
func (e *Longbridge) orderBody(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	opts, err := e.ParseOrderOpts(args, market, orderOpts) // postOnly/reduceOnly are NotSupport
	if err != nil {
		return nil, err
	}
	lbType := strings.ToUpper(utils.PopMapVal(args, ParamOrderType, ""))
	trigger := opts.TriggerPrice
	if lbType == "" {
		switch odType {
		case banexg.OdTypeLimit:
			lbType = "LO"
		case banexg.OdTypeMarket:
			lbType = "MO"
		default:
			return nil, errs.NewMsg(errs.CodeNotSupport, "longbridge order type %q: use limit/market or params orderType", odType)
		}
	}
	if trigger > 0 && lbType != "LIT" && lbType != "MIT" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "triggerPrice needs params orderType LIT or MIT")
	}
	if err = cmp.Or(onlyAmountTrail(opts), rejectRemark(args)); err != nil {
		return nil, err
	}
	sd := strings.ToLower(side)
	if sd != banexg.OdSideBuy && sd != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	qty, err := e.qtyStr(market, lbType, amount)
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{
		"symbol": market.ID, "order_type": lbType, "side": strings.ToUpper(sd[:1]) + sd[1:], "submitted_quantity": qty,
	}
	if acc, ok := args[banexg.ParamAccount]; ok {
		body[banexg.ParamAccount] = acc
	}
	if priced[lbType] {
		p, err := e.PrecPrice(market, price)
		if err != nil || p <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "order type %s requires a positive price", lbType)
		}
		body["submitted_price"] = fmtNum(p)
	}
	if trigger > 0 {
		body["trigger_price"] = fmtNum(trigger)
	}
	if body["time_in_force"], err = e.tifArg(market, opts, body); err != nil {
		return nil, err
	}
	setCondFields(body, args, opts)
	if rth, err := outsideRth(opts.Session); err != nil {
		return nil, err
	} else if rth != "" {
		body["outside_rth"] = rth
	}
	if opts.ClientOrderID != "" {
		body["client_request_id"] = opts.ClientOrderID
	}
	return body, nil
}

// tifArg resolves time_in_force (Day/GTC/GTD) and sets expire_date for GTD: the date of GoodTillDate in the
// market time zone. A GoodTillDate without timeInForce means GTD.
func (e *Longbridge) tifArg(market *banexg.Market, opts *banexg.OrderOpts, body map[string]interface{}) (string, *errs.Error) {
	tif := opts.TimeInForce
	if tif == "" {
		if tif = e.DefaultTif(market); opts.GoodTillDate > 0 {
			tif = "GTD"
		}
	}
	switch tif {
	case "DAY":
		return "Day", nil
	case "GTC":
		return "GTC", nil
	case "GTD":
		if opts.GoodTillDate <= 0 {
			return "", errs.NewMsg(errs.CodeParamRequired, "timeInForce GTD requires params %s (ms)", banexg.ParamGoodTillDate)
		}
		body["expire_date"] = time.UnixMilli(opts.GoodTillDate).In(market.Location()).Format(time.DateOnly)
		return "GTD", nil
	default:
		return "", errs.NewMsg(banexg.TifCode(tif), "longbridge supports timeInForce DAY/GTC/GTD, got %s", tif)
	}
}

func (e *Longbridge) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	market, err := e.loadMarket(symbol, args)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdTrigger|banexg.OrdTrailing|banexg.OrdComment)
	if err != nil {
		return nil, err
	}
	if err = cmp.Or(onlyAmountTrail(opts), rejectRemark(args)); err != nil {
		return nil, err
	}
	lbType := strings.ToUpper(utils.PopMapVal(args, ParamOrderType, ""))
	qty, err := e.qtyStr(market, lbType, amount)
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{"order_id": orderId, "quantity": qty}
	if acc, ok := args[banexg.ParamAccount]; ok {
		body[banexg.ParamAccount] = acc
	}
	if price > 0 {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		body["price"] = fmtNum(p)
	}
	if opts.TriggerPrice > 0 {
		body["trigger_price"] = fmtNum(opts.TriggerPrice)
	}
	setCondFields(body, args, opts)
	if _, err = e.request(MethodTradeReplace, body); err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	return &banexg.Order{ID: orderId, Symbol: market.Symbol, Side: strings.ToLower(side), Price: price, Amount: amount,
		Remaining: amount, Status: banexg.OdStatusOpen, LastUpdateTimestamp: now}, nil
}

func (e *Longbridge) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	args["order_id"] = id
	if _, err := e.request(MethodTradeCancel, args); err != nil {
		return nil, banexg.OrderNotFoundErr(err)
	}
	if symbol != "" {
		symbol = toStd(symbol)
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling, LastUpdateTimestamp: e.MilliSeconds()}, nil
}

func (e *Longbridge) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	args["order_id"] = id
	raw, err := e.request(MethodTradeOrder, args)
	if err != nil {
		return nil, banexg.OrderNotFoundErr(err)
	}
	return parseOrder(raw)
}

// listOrders runs an order list endpoint and parses the orders; hasMore is the 1000-row truncation flag.
func (e *Longbridge) listOrders(method string, args map[string]interface{}) ([]*banexg.Order, bool, *errs.Error) {
	list, err := requestTo[orderList](e, method, args)
	if err != nil {
		return nil, false, err
	}
	res := make([]*banexg.Order, 0, len(list.Orders))
	for _, raw := range list.Orders {
		od, err := parseOrder(raw)
		if err != nil {
			return nil, false, err
		}
		res = append(res, od)
	}
	return res, list.HasMore, nil
}

func symbolArgs(args map[string]interface{}, symbol string) {
	if symbol != "" {
		args["symbol"] = toLB(symbol)
	}
}

// FetchOpenOrders lists live orders from today's order list (complete, the endpoint is not paged).
func (e *Longbridge) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamFullSnapshot)
	symbolArgs(args, symbol)
	args["status"] = openStatuses
	orders, _, err := e.listOrders(MethodTradeToday, args)
	if err != nil {
		return nil, err
	}
	return clipOrders(orders, since, 0, limit), nil
}

// FetchOrders returns history orders (default last 90 days) merged with today's orders, ascending.
// More than 1000 matches in the window fail with an error: narrow since/until.
func (e *Longbridge) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	symbolArgs(args, symbol)
	hist := utils.SafeParams(args)
	if since > 0 {
		hist["start_at"] = strconv.FormatInt(since/1000, 10)
	}
	if until > 0 {
		hist["end_at"] = strconv.FormatInt(until/1000, 10)
	}
	orders, more, err := e.listOrders(MethodTradeHistory, hist)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, errs.NewMsg(errs.CodeRunTime, "longbridge history orders exceed 1000 rows, narrow since/until")
	}
	today, _, err := e.listOrders(MethodTradeToday, args)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var all []*banexg.Order
	for _, od := range append(orders, today...) {
		if !seen[od.ID] {
			seen[od.ID] = true
			all = append(all, od)
		}
	}
	return clipOrders(all, since, until, limit), nil
}

func clipOrders(orders []*banexg.Order, since, until int64, limit int) []*banexg.Order {
	res := orders[:0]
	for _, od := range orders {
		if (since <= 0 || od.Timestamp >= since) && (until <= 0 || od.Timestamp <= until) {
			res = append(res, od)
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res
}

// FetchMyTrades returns executions: today's, or history in [since, until] (1000 per page, paged).
func (e *Longbridge) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	symbolArgs(args, symbol)
	var raws []json.RawMessage
	today, err := requestTo[execList](e, MethodExecToday, args)
	if err != nil {
		return nil, err
	}
	raws = today.Trades
	if since > 0 {
		args["start_at"] = strconv.FormatInt(since/1000, 10)
		if until > 0 {
			args["end_at"] = strconv.FormatInt(until/1000, 10)
		}
		for page := 1; ; page++ {
			args["page"] = page
			hist, err := requestTo[execList](e, MethodExecHistory, args)
			if err != nil {
				return nil, err
			}
			raws = append(raws, hist.Trades...)
			if !hist.HasMore {
				break
			}
		}
	}
	seen := map[string]bool{}
	var res []*banexg.MyTrade
	for _, raw := range raws {
		var x execution
		if err := utils.UnmarshalTo(raw, &x); err != nil {
			return nil, err
		}
		ts := int64(x.TradeDone) * 1000
		if seen[x.TradeID] || ts < since || until > 0 && ts > until {
			continue
		}
		seen[x.TradeID] = true
		info := banexg.NewInfo(raw)
		sd := strings.ToLower(x.Side)
		res = append(res, &banexg.MyTrade{Trade: banexg.Trade{
			ID: x.TradeID, Symbol: toStd(x.Symbol), Side: sd, Amount: float64(x.Quantity), Price: float64(x.Price),
			Cost: float64(x.Quantity * x.Price), Order: x.OrderID, Timestamp: ts, Info: info,
		}, Info: info})
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}
