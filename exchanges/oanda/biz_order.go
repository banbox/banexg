package oanda

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func isDependent(typ string) bool {
	return typ == odTakeProfit || typ == odStopLoss || typ == odTrailingStop
}

// orderBody builds an OANDA order request from banexg arguments.
//
//   - amount is positive base units, side picks the sign of OANDA units (buy +, sell -).
//   - market/limit/stop_market/market_if_touched are entry orders; stopLossPrice, takeProfitPrice and
//     trailingDistance attach on-fill orders to them.
//   - take_profit_market, stop_market with positionId and trailing_stop_market protect an existing trade: params positionId (trade id) plus
//     price (trailing_stop_market: trailingDistance); amount and side are not used.
func (e *Oanda) orderBody(m *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	typ, ok := odTypeIn[strings.ToLower(odType)]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "oanda does not support order type %q", odType)
	}
	trigBy, err := banexg.PopTriggerBy(args, map[string]string{banexg.TriggerByBid: "BID", banexg.TriggerByAsk: "ASK", banexg.TriggerByMid: "MID"})
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdReduceOnly|banexg.OrdTrigger|
		banexg.OrdSLTP|banexg.OrdTrailing|banexg.OrdPosID|banexg.OrdGTD|banexg.OrdPriceBound|banexg.OrdTag|banexg.OrdComment)
	if err != nil {
		return nil, err
	}
	if opts.CallbackRate != 0 || opts.TrailingStep != 0 || opts.Trailing || opts.ActivationPrice != 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "oanda trailing stops only take %s", banexg.ParamTrailingDistance)
	}
	if typ == odStop && opts.PositionID != "" {
		typ = odStopLoss // a stop on an existing trade is its stop loss order
	}
	px := func(v float64) (string, *errs.Error) {
		p, err := e.PrecPrice(m, v)
		return utils.FmtFloat(p), err
	}
	body := map[string]interface{}{"type": typ}
	if opts.TriggerPrice > 0 {
		if typ == odMarket || typ == odLimit || typ == odTrailingStop {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s orders take no %s", odType, banexg.ParamTriggerPrice)
		}
		price = opts.TriggerPrice
	}
	if isDependent(typ) {
		if opts.StopLossPrice != 0 || opts.TakeProfitPrice != 0 || opts.PriceBound != 0 || typ != odTrailingStop && opts.TrailingDistance != 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s orders on a trade take no stop loss, take profit, trailing distance or price bound", odType)
		}
	} else if opts.PositionID != "" { // it would open a position instead of closing the trade
		return nil, errs.NewMsg(errs.CodeNotSupport, "oanda %s orders cannot target a trade by %s", odType, banexg.ParamPositionId)
	}
	tif := opts.TimeInForce
	if opts.GoodTillDate > 0 {
		body["gtdTime"] = fmtTime(opts.GoodTillDate)
		if tif == "" {
			tif = banexg.TimeInForceGTD
		}
	}
	if tif == banexg.TimeInForceGTX || tif == banexg.TimeInForcePO {
		return nil, errs.NewMsg(errs.CodeNotSupport, "oanda has no post-only orders")
	}
	if isDependent(typ) {
		tid := opts.PositionID
		if tid == "" {
			return nil, errs.NewMsg(errs.CodeParamRequired, "%s orders need params[%q]", odType, banexg.ParamPositionId)
		}
		body["tradeID"] = tid
		if typ == odTrailingStop {
			if body["distance"], err = px(opts.TrailingDistance); err != nil {
				return nil, err
			}
		} else if price <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "%s orders need a price", odType)
		} else if body["price"], err = px(price); err != nil {
			return nil, err
		}
		if tif != "" {
			body["timeInForce"] = tif
		}
	} else {
		side = strings.ToLower(side)
		if side != banexg.OdSideBuy && side != banexg.OdSideSell {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
		}
		amt, err := e.PrecAmount(m, amount)
		if err != nil {
			return nil, err
		}
		if amt <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the unit precision of %s", amount, m.Symbol)
		}
		if side == banexg.OdSideSell {
			amt = -amt
		}
		body["instrument"], body["units"] = m.ID, utils.FmtFloat(amt)
		if typ == odMarket {
			if tif == "" {
				tif = banexg.TimeInForceFOK
			} else if tif != banexg.TimeInForceFOK && tif != banexg.TimeInForceIOC {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "market orders accept FOK or IOC, got %s", tif)
			}
		} else {
			if price <= 0 {
				return nil, errs.NewMsg(errs.CodeParamRequired, "%s orders need a price", odType)
			}
			if body["price"], err = px(price); err != nil {
				return nil, err
			}
			if tif == "" {
				tif = banexg.TimeInForceGTC
			}
		}
		body["timeInForce"] = tif
		if fill := utils.PopMapVal(args, ParamPositionFill, ""); fill != "" {
			body["positionFill"] = strings.ToUpper(fill)
		} else if opts.ReduceOnly {
			body["positionFill"] = "REDUCE_ONLY"
		}
		if pb := opts.PriceBound; pb > 0 {
			if body["priceBound"], err = px(pb); err != nil {
				return nil, err
			}
		}
		for field, v := range map[string]float64{"stopLossOnFill": opts.StopLossPrice, "takeProfitOnFill": opts.TakeProfitPrice} {
			if v > 0 {
				p, err := px(v)
				if err != nil {
					return nil, err
				}
				body[field] = map[string]interface{}{"price": p}
			}
		}
		if v := opts.TrailingDistance; v > 0 {
			d, err := px(v)
			if err != nil {
				return nil, err
			}
			body["trailingStopLossOnFill"] = map[string]interface{}{"distance": d}
		}
	}
	if v := cmp.Or(trigBy, strings.ToUpper(utils.PopMapVal(args, "triggerCondition", ""))); v != "" {
		body["triggerCondition"] = v
	}
	ext := map[string]interface{}{}
	for field, v := range map[string]string{"id": opts.ClientOrderID, "tag": opts.Tag, "comment": opts.Comment} {
		if v != "" {
			ext[field] = v
		}
	}
	if len(ext) > 0 {
		body["clientExtensions"] = ext
	}
	return body, nil
}

func (e *Oanda) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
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
	raw, err := e.call("CreateOrder", MethodPostOrder, banexg.AccParams(args, "order", body), true)
	if err != nil {
		return nil, err
	}
	return e.parseOrderRsp(raw, e.accCcy(args))
}

// orderSpec returns the OANDA order specifier: the order id, or the client id prefixed by "@".
func orderSpec(id string, args map[string]interface{}) (string, *errs.Error) {
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id != "" {
		return id, nil
	}
	if cid == "" {
		return "", errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	return "@" + cid, nil
}

// EditOrder replaces a pending order (OANDA cancels it and creates a new one with a new id, which is
// returned). Unset amount/price and params keep the values of the current order.
func (e *Oanda) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	spec, err := orderSpec(orderId, args)
	if err != nil {
		return nil, err
	}
	var cur struct {
		Order json.RawMessage `json:"order"`
	}
	if err = e.get("EditOrder", MethodGetOrder, banexg.AccParams(args, "orderSpecifier", spec), &cur); err != nil {
		return nil, err
	}
	var o OrderRaw
	if err = utils.UnmarshalTo(cur.Order, &o); err != nil {
		return nil, err
	}
	old := e.parseOrder(&o, nil)
	if side == "" {
		side = old.Side
	}
	if amount <= 0 {
		amount = old.Amount
	}
	if price <= 0 {
		price = max(old.TriggerPrice, old.Price)
	}
	// REST orders report enums like POSITION_DEFAULT / TRIGGER_DEFAULT, requests take DEFAULT
	enum := func(v, prefix string) string { return strings.TrimPrefix(v, prefix) }
	keep := map[string]interface{}{
		banexg.ParamTimeInForce: o.TimeInForce, ParamPositionFill: enum(o.PositionFill, "POSITION_"),
		banexg.ParamPositionId: o.TradeID, "triggerCondition": enum(o.TriggerCondition, "TRIGGER_"), banexg.ParamPriceBound: float64(o.PriceBound),
		banexg.ParamGoodTillDate: int64(o.GtdTime), banexg.ParamStopLossPrice: old.StopLossPrice,
		banexg.ParamTakeProfitPrice: old.TakeProfitPrice,
	}
	if o.Type == odTrailingStop {
		keep[banexg.ParamTrailingDistance] = float64(o.Distance)
	}
	if o.TrailingStopLossOnFill != nil {
		keep[banexg.ParamTrailingDistance] = float64(o.TrailingStopLossOnFill.Distance)
	}
	if isDependent(o.Type) { // dependent orders carry their own price, not on-fill prices
		delete(keep, banexg.ParamStopLossPrice)
		delete(keep, banexg.ParamTakeProfitPrice)
	}
	for k, v := range keep {
		if _, ok := args[k]; !ok {
			args[k] = v
		}
	}
	body, err := e.orderBody(market, old.Type, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	raw, err := e.call("EditOrder", MethodPutOrder, banexg.AccParams(args, "orderSpecifier", spec, "order", body), true)
	if err != nil {
		return nil, err
	}
	return e.parseOrderRsp(raw, e.accCcy(args))
}

func (e *Oanda) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	spec, err := orderSpec(id, args)
	if err != nil {
		return nil, err
	}
	raw, err := e.call("CancelOrder", MethodCancelOrder, banexg.AccParams(args, "orderSpecifier", spec), true)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Cancel struct {
			OrderID       string `json:"orderID"`
			ClientOrderID string `json:"clientOrderID"`
			Time          Time   `json:"time"`
		} `json:"orderCancelTransaction"`
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	info := banexg.NewInfo(raw)
	return &banexg.Order{ID: rsp.Cancel.OrderID, ClientOrderID: rsp.Cancel.ClientOrderID, Symbol: symbol,
		Status: banexg.OdStatusCanceled, LastUpdateTimestamp: int64(rsp.Cancel.Time), Info: info}, nil
}

// accCcy returns the account currency for fees; "" when the summary cannot be read.
func (e *Oanda) accCcy(args map[string]interface{}) string {
	if sum, _, err := e.accSummary(args, false); err == nil {
		return sum.Currency
	}
	return ""
}

// parseOrder converts an OANDA order (REST object or creating transaction) to a banexg order. OANDA reports
// no filled quantity on orders: a FILLED order is filled completely, fill details come from the fill transaction.
func (e *Oanda) parseOrder(o *OrderRaw, info *banexg.Info) *banexg.Order {
	typ := strings.TrimSuffix(o.Type, "_ORDER")
	od := &banexg.Order{
		Info:                info,
		ID:                  o.ID,
		ClientOrderID:       o.ClientExtensions.ID,
		Timestamp:           int64(max(o.CreateTime, o.Time)),
		LastUpdateTimestamp: int64(max(o.FilledTime, o.CancelledTime)),
		Symbol:              e.symbolOf(o.Instrument),
		Type:                odTypeOut[typ],
		TimeInForce:         o.TimeInForce,
		ExpireTime:          int64(o.GtdTime),
		Amount:              math.Abs(float64(o.Units)),
		ReduceOnly:          o.PositionFill == "REDUCE_ONLY" || isDependent(typ),
		Status:              banexg.OdStatusOpen,
	}
	switch {
	case o.Units > 0:
		od.Side = banexg.OdSideBuy
	case o.Units < 0:
		od.Side = banexg.OdSideSell
	}
	switch typ {
	case odLimit:
		od.Price = float64(o.Price)
	case odStop, odMarketIfTouched:
		od.TriggerPrice, od.StopPrice = float64(o.Price), float64(o.Price)
	case odTakeProfit:
		od.TriggerPrice, od.TakeProfitPrice = float64(o.Price), float64(o.Price)
	case odStopLoss:
		od.TriggerPrice, od.StopLossPrice = float64(o.Price), float64(o.Price)
	}
	if o.TakeProfitOnFill != nil {
		od.TakeProfitPrice = float64(o.TakeProfitOnFill.Price)
	}
	if o.StopLossOnFill != nil {
		od.StopLossPrice = float64(o.StopLossOnFill.Price)
	}
	switch o.State {
	case "FILLED", "TRIGGERED":
		od.Status, od.Filled = banexg.OdStatusFilled, od.Amount
	case "CANCELLED":
		od.Status = banexg.OdStatusCanceled
	}
	od.Remaining = od.Amount - od.Filled
	return od
}

// applyFill adds the execution of an ORDER_FILL transaction to the order.
func applyFill(od *banexg.Order, t *Tx, ccy string) {
	od.Filled, od.Average = math.Abs(float64(t.Units)), t.fillPrice()
	od.Cost = od.Filled * od.Average
	od.Remaining = max(od.Amount-od.Filled, 0)
	od.LastTradeTimestamp, od.LastUpdateTimestamp = int64(t.Time), int64(t.Time)
	od.Fee = &banexg.Fee{Currency: ccy, Cost: float64(t.Commission)}
	od.Status = banexg.OdStatusPartFilled
	if od.Amount == 0 || od.Remaining == 0 {
		od.Status = banexg.OdStatusFilled
	}
}

// parseOrderRsp reads the response of order creation or replacement: the creating transaction plus, when
// the order executed or was cancelled right away, its fill / cancel transaction.
func (e *Oanda) parseOrderRsp(raw json.RawMessage, ccy string) (*banexg.Order, *errs.Error) {
	var rsp struct {
		Create *OrderRaw `json:"orderCreateTransaction"`
		Fill   *Tx       `json:"orderFillTransaction"`
		Cancel *struct {
			OrderID string `json:"orderID"`
			Reason  string `json:"reason"`
			Time    Time   `json:"time"`
		} `json:"orderCancelTransaction"`
	}
	if err := utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	if rsp.Create == nil {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "order response has no orderCreateTransaction")
	}
	info := banexg.NewInfo(raw)
	od := e.parseOrder(rsp.Create, info)
	if rsp.Fill != nil {
		applyFill(od, rsp.Fill, ccy)
	}
	if c := rsp.Cancel; c != nil && c.OrderID == od.ID { // a replace response also carries the cancel of the old order
		od.LastUpdateTimestamp = int64(c.Time)
		if od.Status != banexg.OdStatusFilled {
			od.Status = banexg.OdStatusCanceled
			if c.Reason == "TIME_IN_FORCE_EXPIRED" {
				od.Status = banexg.OdStatusExpired
			}
		}
	}
	return od, nil
}

func (e *Oanda) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	spec, err := orderSpec(id, args)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Order json.RawMessage `json:"order"`
	}
	if err = e.get("FetchOrder", MethodGetOrder, banexg.AccParams(args, "orderSpecifier", spec), &rsp); err != nil {
		return nil, err
	}
	var o OrderRaw
	if err = utils.UnmarshalTo(rsp.Order, &o); err != nil {
		return nil, err
	}
	info := banexg.NewInfo(rsp.Order)
	od := e.parseOrder(&o, info)
	if o.FillingTransactionID != "" { // average price and commission live on the fill transaction
		var tx struct {
			Transaction Tx `json:"transaction"`
		}
		p := banexg.AccParams(args, "transactionID", o.FillingTransactionID)
		if err = e.get("FetchOrder", MethodTxGet, p, &tx); err != nil {
			return nil, err
		}
		applyFill(od, &tx.Transaction, e.accCcy(args))
	}
	return od, nil
}

func (e *Oanda) parseOrders(rows []json.RawMessage) ([]*banexg.Order, []*OrderRaw, *errs.Error) {
	items, infos, err := utils.DecodeRows[OrderRaw](rows)
	if err != nil {
		return nil, nil, err
	}
	res := make([]*banexg.Order, len(items))
	for i, o := range items {
		res[i] = e.parseOrder(o, infos[i])
	}
	return res, items, nil
}

// FetchOrders lists orders of any state of one symbol, ascending by id. Without since the newest `limit`
// orders are returned (default 50).
func (e *Oanda) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	want := limit
	if want <= 0 && since <= 0 {
		want = 50
	}
	var res []*banexg.Order
	before := ""
	for {
		p := banexg.AccParams(args, "state", "ALL", "instrument", market.ID, "count", min(max(want, 50), 500))
		if want <= 0 {
			p["count"] = 500
		}
		if before != "" {
			p["beforeID"] = before
		}
		var rsp struct {
			Orders []json.RawMessage `json:"orders"`
		}
		if err = e.get("FetchOrders", MethodGetOrders, p, &rsp); err != nil {
			return nil, err
		}
		rows, _, err := e.parseOrders(rsp.Orders)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(rows, func(a, b *banexg.Order) int { return idNum(b.ID) - idNum(a.ID) }) // newest first
		for _, od := range rows {
			if since <= 0 || od.Timestamp >= since {
				res = append(res, od)
			}
		}
		oldest := len(rows) > 0 && since > 0 && rows[len(rows)-1].Timestamp < since
		if len(rows) < int(p["count"].(int)) || oldest || want > 0 && len(res) >= want {
			break
		}
		before = rows[len(rows)-1].ID
	}
	slices.Reverse(res)
	return utils.Clip(res, since <= 0, want), nil
}

func idNum(id string) int {
	n, _ := strconv.Atoi(id)
	return n
}

// FetchOpenOrders lists all pending orders (entry orders and trade protection orders); the result is
// always complete, so ParamFullSnapshot needs no special handling.
func (e *Oanda) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	market, err := e.optMarket(symbol)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Orders []json.RawMessage `json:"orders"`
	}
	if err = e.get("FetchOpenOrders", MethodPendingOrders, banexg.AccParams(args), &rsp); err != nil {
		return nil, err
	}
	rows, _, err := e.parseOrders(rsp.Orders)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for _, od := range rows {
		if (market == nil || od.Symbol == market.Symbol) && od.Timestamp >= since {
			res = append(res, od)
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Order) int { return idNum(a.ID) - idNum(b.ID) })
	return utils.Clip(res, false, limit), nil
}
