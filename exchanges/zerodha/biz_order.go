package zerodha

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var tagPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,20}$`)

// shares converts an order amount (shares, or lots for derivatives) to the share quantity Kite takes.
func shares(m *banexg.Market, amount float64) float64 { return math.Round(amount * lotOf(m)) }

// validityOf maps the time in force to the Kite validity: DAY (default), IOC or TTL (needs params[ParamValidityTTL]).
func validityOf(tif string, args map[string]interface{}) (string, string, *errs.Error) {
	ttl := utils.PopMapVal(args, ParamValidityTTL, 0)
	switch tif {
	case "DAY":
		return "DAY", "", nil
	case banexg.TimeInForceIOC:
		return "IOC", "", nil
	case "TTL":
		if ttl <= 0 {
			return "", "", errs.NewMsg(errs.CodeParamRequired, "timeInForce TTL needs params[%s] minutes", ParamValidityTTL)
		}
		return "TTL", fmtNum(float64(ttl)), nil
	}
	return "", "", errs.NewMsg(banexg.TifCode(tif), "zerodha supports timeInForce DAY, IOC and TTL, got %q", tif)
}

// protection is market_protection in percent: banexg.ParamSlippage (a ratio), else params[ParamMarketProtection].
func protection(opts *banexg.OrderOpts, args map[string]interface{}, def float64) float64 {
	if opts.Slippage > 0 {
		return math.Round(opts.Slippage*1e6) / 1e4
	}
	return utils.PopMapVal(args, ParamMarketProtection, def)
}

// setIf adds key=value to body when value is not empty.
func setIf(body map[string]interface{}, key, value string) {
	if value != "" {
		body[key] = value
	}
}

func (e *Zerodha) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	kind, ok := kiteOrderType[strings.ToLower(odType)]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "zerodha supports limit, market, stop_limit and stop_market orders, got %q", odType)
	}
	var txn string
	switch strings.ToLower(side) {
	case banexg.OdSideBuy:
		txn = "BUY"
	case banexg.OdSideSell:
		txn = "SELL"
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTifDefault|banexg.OrdTrigger|banexg.OrdSlippage)
	if err != nil {
		return nil, err
	}
	validity, ttl, err := validityOf(opts.TimeInForce, args)
	if err != nil {
		return nil, err
	}
	qty, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if qty <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "order amount %v is below the minimum quantity (%v)", amount, m.Precision.Amount)
	}
	if err = m.CheckBoardLot(qty); err != nil {
		return nil, err
	}
	body := map[string]interface{}{
		"exchange": m.Info.Map()["exchange"], "tradingsymbol": m.Info.Map()["tradingsymbol"], "transaction_type": txn,
		"order_type": kind, "quantity": fmtNum(shares(m, qty)), "validity": validity,
	}
	setIf(body, "validity_ttl", ttl)
	product := strings.ToUpper(utils.PopMapVal(args, ParamProduct, ""))
	if product == "" {
		if product = productCNC; m.Contract {
			product = productNRML
		}
	}
	body["product"] = product
	variety := strings.ToLower(utils.PopMapVal(args, ParamVariety, varietyRegular))
	if kind == "LIMIT" || kind == "SL" {
		if price <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "%s order needs a price", kind)
		}
		if price, err = e.PrecPrice(m, price); err != nil {
			return nil, err
		}
		body["price"] = fmtNum(price)
	}
	trigger := opts.TriggerPrice
	if kind == "SL" || kind == "SL-M" {
		if trigger <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "%s order needs params[%s]", kind, banexg.ParamTriggerPrice)
		}
	}
	if trigger > 0 {
		if (kind == "MARKET" || kind == "LIMIT") && variety != varietyCover { // only cover orders have a stop leg
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market or stop_limit order, or %s %s", banexg.ParamTriggerPrice, ParamVariety, varietyCover)
		}
		if trigger, err = e.PrecPrice(m, trigger); err != nil {
			return nil, err
		}
		body["trigger_price"] = fmtNum(trigger)
	}
	if opts.Slippage > 0 && kind != "MARKET" && kind != "SL-M" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s applies to market and stop_market orders", banexg.ParamSlippage)
	}
	if kind == "MARKET" || kind == "SL-M" {
		if mp := protection(opts, args, -1); mp != 0 {
			body["market_protection"] = fmtNum(mp)
		}
	}
	if tag := opts.ClientOrderID; tag != "" {
		if !tagPattern.MatchString(tag) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "zerodha tag must be 1-20 alphanumeric characters, got %q", tag)
		}
		body["tag"] = tag
	}
	if dq := utils.PopMapVal(args, ParamDisclosedQty, 0.0); dq > 0 {
		body["disclosed_quantity"] = fmtNum(dq)
	}
	if legs := utils.PopMapVal(args, ParamIcebergLegs, 0); legs > 0 {
		body["iceberg_legs"] = legs
	}
	if iq := utils.PopMapVal(args, ParamIcebergQty, 0.0); iq > 0 {
		body["iceberg_quantity"] = fmtNum(iq)
	}
	setIf(body, "auction_number", utils.PopMapVal(args, ParamAuctionNumber, ""))
	if utils.PopMapVal(args, ParamAutoSlice, false) {
		body["autoslice"] = "true"
	}
	body["variety"] = variety
	if err = e.quota.place(e.MilliSeconds()); err != nil {
		return nil, err
	}
	send.Mark(opts.ClientOrderID)
	data, err := e.RequestData("CreateOrder", MethodPlaceOrder, banexg.AccParams(args, mapToKV(body)...))
	if err != nil {
		return nil, err
	}
	var ack struct {
		OrderID  string                   `json:"order_id"`
		Children []map[string]interface{} `json:"children"`
	}
	if err = utils.UnmarshalTo(data, &ack); err != nil {
		return nil, err
	}
	e.varieties.Store(ack.OrderID, variety)
	od := &banexg.Order{
		ID: ack.OrderID, Symbol: m.Symbol, Side: strings.ToLower(side), Type: bexOrderType[kind], TimeInForce: validity,
		Status: banexg.OdStatusOpen, Price: price, TriggerPrice: trigger, Amount: qty, Remaining: qty,
		ClientOrderID: utils.PopMapVal(body, "tag", ""), Timestamp: e.MilliSeconds(),
		Info: banexg.InfoOf(map[string]interface{}{"order_id": ack.OrderID, "children": ack.Children}),
	}
	od.Datetime = utils.ISO8601(od.Timestamp)
	return od, nil
}

func mapToKV(m map[string]interface{}) []interface{} {
	res := make([]interface{}, 0, len(m)*2)
	for k, v := range m {
		res = append(res, k, v)
	}
	return res
}

// varietyOf returns the variety of an order: params[ParamVariety], else the one remembered from CreateOrder, else
// the one the order history reports.
func (e *Zerodha) varietyOf(caller, id string, args map[string]interface{}) (string, *errs.Error) {
	if v := strings.ToLower(utils.PopMapVal(args, ParamVariety, "")); v != "" {
		return v, nil
	}
	if v, ok := e.varieties.Load(id); ok {
		return v.(string), nil
	}
	rows, _, err := e.orderHistory(caller, id, args)
	if err != nil {
		return "", err
	}
	return rows[len(rows)-1].Variety, nil
}

// CancelOrder cancels an open order; it stays canceling until the order list or the postback confirms it.
// params[ParamParentOrderID] is needed for the second leg of cover orders.
func (e *Zerodha) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	variety, err := e.varietyOf("CancelOrder", id, args)
	if err != nil {
		return nil, err
	}
	req := banexg.AccParams(args, "variety", variety, "order_id", id)
	if parent := utils.PopMapVal(args, ParamParentOrderID, ""); parent != "" {
		req["parent_order_id"] = parent
	}
	if _, err = e.RequestData("CancelOrder", MethodCancelOrder, req); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling}, nil
}

// EditOrder modifies an open order: amount is the new total quantity of the order (amount <= 0 keeps it), price <= 0
// keeps the price. params: ParamTriggerPrice, ParamValidityTTL, ParamDisclosedQty, ParamMarketProtection,
// ParamParentOrderID, ParamVariety.
func (e *Zerodha) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdTif|banexg.OrdTrigger|banexg.OrdSlippage)
	if err != nil {
		return nil, err
	}
	variety, err := e.varietyOf("EditOrder", orderId, args)
	if err != nil {
		return nil, err
	}
	req := banexg.AccParams(args, "variety", variety, "order_id", orderId)
	od := &banexg.Order{ID: orderId, Symbol: m.Symbol, Side: strings.ToLower(side), Status: banexg.OdStatusOpen, Timestamp: e.MilliSeconds()}
	if amount > 0 {
		if od.Amount, err = e.PrecAmount(m, amount); err != nil {
			return nil, err
		}
		req["quantity"] = fmtNum(shares(m, od.Amount))
		od.Remaining = od.Amount
	}
	if price > 0 {
		if od.Price, err = e.PrecPrice(m, price); err != nil {
			return nil, err
		}
		req["price"] = fmtNum(od.Price)
	}
	if trigger := opts.TriggerPrice; trigger > 0 {
		if od.TriggerPrice, err = e.PrecPrice(m, trigger); err != nil {
			return nil, err
		}
		req["trigger_price"] = fmtNum(od.TriggerPrice)
	}
	if dq := utils.PopMapVal(args, ParamDisclosedQty, 0.0); dq > 0 {
		req["disclosed_quantity"] = fmtNum(dq)
	}
	if mp := protection(opts, args, 0); mp != 0 {
		req["market_protection"] = fmtNum(mp)
	}
	if opts.TimeInForce != "" {
		validity, ttl, err := validityOf(opts.TimeInForce, args)
		if err != nil {
			return nil, err
		}
		req["validity"] = validity
		setIf(req, "validity_ttl", ttl)
	}
	if parent := utils.PopMapVal(args, ParamParentOrderID, ""); parent != "" {
		req["parent_order_id"] = parent
	}
	if err = e.quota.modify(e.MilliSeconds(), orderId); err != nil {
		return nil, err
	}
	data, err := e.RequestData("EditOrder", MethodModifyOrder, req)
	if err != nil {
		return nil, err
	}
	var ack struct {
		OrderID string `json:"order_id"`
	}
	if err = utils.UnmarshalTo(data, &ack); err != nil {
		return nil, err
	}
	if ack.OrderID != "" {
		od.ID = ack.OrderID
	}
	od.Datetime = utils.ISO8601(od.Timestamp)
	od.Info = banexg.InfoOf(map[string]interface{}{"order_id": od.ID})
	return od, nil
}

// orderHistory returns the states an order passed through, oldest first.
func (e *Zerodha) orderHistory(caller, id string, args map[string]interface{}) ([]*orderRow, []*banexg.Info, *errs.Error) {
	if id == "" {
		return nil, nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	data, err := e.RequestData(caller, MethodOrderHist, banexg.AccParams(args, "order_id", id))
	if err != nil {
		return nil, nil, err
	}
	rows, infos, err := utils.DecodeList[orderRow](data)
	if err != nil {
		return nil, nil, err
	}
	if len(rows) == 0 {
		return nil, nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", id)
	}
	return rows, infos, nil
}

// FetchOrder returns the latest state of an order of the current or a past day.
func (e *Zerodha) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, infos, err := e.orderHistory("FetchOrder", id, utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	n := len(rows) - 1
	return e.parseOrder(rows[n], infos[n]), nil
}

// FetchOrders lists the orders of the current trading day (the API serves no older ones), ascending by time.
func (e *Zerodha) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	data, err := e.RequestData("FetchOrders", MethodOrders, banexg.AccParams(params))
	if err != nil {
		return nil, err
	}
	rows, infos, err := utils.DecodeList[orderRow](data)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, r := range rows {
		od := e.parseOrder(r, infos[i])
		if (symbol == "" || od.Symbol == symbol) && od.Timestamp >= since {
			res = append(res, od)
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			return res[:limit], nil
		}
		return res[len(res)-limit:], nil
	}
	return res, nil
}

func (e *Zerodha) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	orders, err := e.FetchOrders(symbol, since, 0, params)
	if err != nil {
		return nil, err
	}
	res := orders[:0]
	for _, od := range orders {
		if od.Status == banexg.OdStatusOpen || od.Status == banexg.OdStatusPartFilled {
			res = append(res, od)
		}
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// parseOrder converts an order of the order APIs or of a postback. A cancelled or rejected order keeps what it filled.
func (e *Zerodha) parseOrder(r *orderRow, info *banexg.Info) *banexg.Order {
	m := e.marketByKey(r.Exchange, r.TradingSymbol)
	lot := lotOf(m)
	status, ok := statusMap[strings.ToUpper(r.Status)]
	if !ok {
		status = banexg.OdStatusOpen
	}
	amount, filled := float64(r.Quantity)/lot, float64(r.Filled)/lot
	if status == banexg.OdStatusOpen && filled > 0 {
		status = banexg.OdStatusPartFilled
	}
	side := banexg.OdSideBuy
	if strings.EqualFold(r.TransactionType, "SELL") {
		side = banexg.OdSideSell
	}
	ts := parseIST(r.OrderTime)
	od := &banexg.Order{
		Info: info, ID: r.OrderID, ClientOrderID: r.Tag, Datetime: utils.ISO8601(ts), Timestamp: ts, Status: status,
		LastUpdateTimestamp: max(ts, parseIST(r.ExchangeTime), parseIST(r.ExchangeUpdate)),
		Symbol:              e.symbolOf(r.Exchange, r.TradingSymbol), Type: bexOrderType[strings.ToUpper(r.OrderType)],
		TimeInForce: r.Validity, Side: side, PositionSide: banexg.PosSideBoth, Price: float64(r.Price), TriggerPrice: float64(r.TriggerPrice),
		Average: float64(r.AveragePrice), Amount: amount, Filled: filled, Remaining: math.Max(amount-filled, 0),
		Cost: filled * float64(r.AveragePrice), // Filled x Average in lots: no ContractSize (banexg.Order convention)
	}
	if banexg.IsOrderDone(status) {
		od.Remaining = 0
	}
	if r.Variety != "" {
		e.varieties.Store(r.OrderID, r.Variety)
	}
	return od
}
