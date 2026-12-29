package cryptocom

import (
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const dayMs = int64(24 * 3600 * 1000)

func orderStatus(status string, filled float64) string {
	switch status {
	case "PENDING", "NEW", "ACTIVE":
		if filled > 0 {
			return banexg.OdStatusPartFilled
		}
		return banexg.OdStatusOpen
	case "FILLED":
		return banexg.OdStatusFilled
	case "CANCELED":
		return banexg.OdStatusCanceled
	case "REJECTED":
		return banexg.OdStatusRejected
	case "EXPIRED":
		return banexg.OdStatusExpired
	}
	return status
}

// amountMul converts contracts to the banexg amount unit: base units for crypto perpetuals and futures; the
// non-crypto (CFD) ones are lot-quoted, their amounts stay in contracts of ContractSize units.
func amountMul(m *banexg.Market) float64 {
	if m != nil && m.Asset != "" {
		return 1
	}
	return banexg.SizeMul(m)
}

func (e *Cryptocom) parseOrder(o *OrderRsp, info *banexg.Info) *banexg.Order {
	m := e.MarketByID(o.Instrument, "")
	mul := amountMul(m) // contracts -> base units
	filled, amount := float64(o.CumQuantity)*mul, float64(o.Quantity)*mul
	created, updated := int64(o.CreateTime), int64(o.UpdateTime)
	od := &banexg.Order{
		Info:                info,
		ID:                  string(o.OrderID),
		ClientOrderID:       o.ClientOid,
		Timestamp:           created,
		Datetime:            utils.ISO8601(created),
		LastUpdateTimestamp: updated,
		Status:              orderStatus(o.Status, filled),
		Symbol:              e.SymbolByID(o.Instrument, ""),
		Type:                orderTypeBack[o.OrderType],
		TimeInForce:         tifBack[o.TimeInForce],
		Side:                strings.ToLower(o.Side),
		Price:               float64(o.LimitPrice),
		Average:             float64(o.AvgPrice),
		Amount:              amount,
		Filled:              filled,
		Remaining:           math.Max(amount-filled, 0),
		TriggerPrice:        float64(o.RefPrice),
		Cost:                float64(o.CumValue),
		PostOnly:            slices.Contains(o.ExecInst, execPostOnly) || slices.Contains(o.ExecInst, "SMART_POST_ONLY"),
		ReduceOnly:          slices.Contains(o.ExecInst, execReduce),
	}
	switch o.OrderType {
	case odStopLoss, odStopLimit:
		od.StopLossPrice = od.TriggerPrice
	case odTakeProfit, odTakeLimit:
		od.TakeProfitPrice = od.TriggerPrice
	}
	if filled > 0 {
		od.LastTradeTimestamp = updated
	}
	if m != nil && m.Contract {
		od.PositionSide = banexg.PosSideBoth // net positions only
	}
	if fee := math.Abs(float64(o.CumFee)); fee != 0 {
		od.Fee = &banexg.Fee{Currency: o.FeeCurrency, Cost: fee}
	}
	return od
}

func (e *Cryptocom) parseMyTrade(t *MyTradeRsp, info *banexg.Info) *banexg.MyTrade {
	m := e.MarketByID(t.Instrument, "")
	amount, price := float64(t.Quantity)*amountMul(m), float64(t.Price)
	maker := strings.EqualFold(t.TakerSide, "MAKER")
	tr := banexg.Trade{
		ID: string(t.TradeID), Symbol: e.SymbolByID(t.Instrument, ""), Side: strings.ToLower(t.Side), Amount: amount,
		Price: price, Cost: amount * price, Order: string(t.OrderID), Timestamp: int64(t.CreateTime), Maker: maker, Info: info,
	}
	if fee := -float64(t.Fees); fee != 0 { // fees are negative when deducted; positive is a rebate
		tr.Fee = &banexg.Fee{Currency: t.FeeCurrency, Cost: fee, IsMaker: maker}
	}
	mt := &banexg.MyTrade{Trade: tr, Filled: amount, ClientID: t.ClientOid, Average: price, Info: info}
	if m != nil && m.Contract {
		mt.PosSide = banexg.PosSideBoth
	}
	return mt
}

// triggerType resolves the order type of a trigger order: stop loss and take profit orders become market
// orders (STOP_LOSS / TAKE_PROFIT) or limit orders (STOP_LIMIT / TAKE_PROFIT_LIMIT) once ref_price is reached.
func triggerType(take, limit bool) string {
	switch {
	case take && limit:
		return odTakeLimit
	case take:
		return odTakeProfit
	case limit:
		return odStopLimit
	}
	return odStopLoss
}

// applyTif sets time_in_force and exec_inst; post only orders are good till cancel.
func applyTif(req map[string]interface{}, o *banexg.OrderOpts, odType string) *errs.Error {
	tif := o.TimeInForce
	var inst []string
	if o.PostOnly {
		if banexg.IsMarketOrder(odType) {
			return errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		if tif == "" {
			tif = banexg.TimeInForceGTC
		}
		inst = append(inst, execPostOnly)
	}
	if v, ok := tifMap[tif]; ok {
		req["time_in_force"] = v
	} else if tif != "" {
		return errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce: %s", tif)
	}
	if o.ReduceOnly {
		inst = append(inst, execReduce)
	}
	if len(inst) > 0 {
		req["exec_inst"] = inst
	}
	return nil
}

// CreateOrder places a limit or market order; stopLossPrice/takeProfitPrice/triggerPrice params make it a trigger
// order (private/advanced/create-order). Orders are accepted asynchronously: the returned order only carries the
// request and the new ids with status open, the outcome follows via FetchOrder or WatchMyTrades.
func (e *Cryptocom) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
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
	switch odType {
	case banexg.OdTypeMarket, banexg.OdTypeLimit, banexg.OdTypeStopMarket, banexg.OdTypeStopLimit,
		banexg.OdTypeTakeProfitMarket, banexg.OdTypeTakeProfitLimit:
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "cryptocom does not support order type %s", odType)
	}
	supported := banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdTrigger | banexg.OrdSLTP | banexg.OrdCost
	if market.Contract {
		supported |= banexg.OrdReduceOnly
	}
	opts, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	trigger, take, err := opts.OneTrigger(odType) // a plain triggerPrice counts as stop loss
	if err != nil {
		return nil, err
	}
	market_ := banexg.IsMarketOrder(odType)
	notional := opts.Cost
	req, method := args, MethodCreateOrder
	req["instrument_name"], req["side"] = market.ID, strings.ToUpper(side)
	if notional > 0 && market_ && side == banexg.OdSideBuy && trigger == 0 {
		req["notional"] = utils.FmtFloat(notional) // market buy spending a quote amount
	} else {
		amt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		if amt <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum order size (%v)", amount, market.Precision.Amount)
		}
		req["quantity"] = utils.FmtFloat(amt / amountMul(market))
	}
	limit := !market_ && price > 0
	if !market_ && price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price is required for %s orders", odType)
	}
	switch {
	case trigger > 0:
		method = MethodAdvCreateOrder
		req["type"] = triggerType(take, limit)
		ref, err := e.PrecPrice(market, trigger)
		if err != nil {
			return nil, err
		}
		req["ref_price"] = utils.FmtFloat(ref)
	case limit:
		req["type"] = odLimit
	default:
		req["type"] = odMarket
	}
	if limit {
		px, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		req["price"] = utils.FmtFloat(px)
	}
	if err = applyTif(req, opts, odType); err != nil {
		return nil, err
	}
	if cid := opts.ClientOrderID; cid != "" {
		if len(cid) > maxClientOid {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "cryptocom client order id (client_oid) allows at most %d characters", maxClientOid)
		}
		req["client_oid"] = cid
	}
	if market.Spot && method == MethodCreateOrder {
		req["spot_margin"] = "SPOT"
	}
	send.Mark(opts.ClientOrderID)
	ack, info, err := banexg.RequestItem[OrderAck](e.Exchange, "CreateOrder", method, req)
	if err != nil {
		return nil, err
	}
	od := &banexg.Order{
		Info: info, ID: string(ack.OrderID), ClientOrderID: ack.ClientOid, Symbol: market.Symbol, Side: side,
		Status: banexg.OdStatusOpen, Amount: amount, Remaining: amount, Price: price, TriggerPrice: trigger,
		Timestamp: e.MilliSeconds(), Type: orderTypeBack[req["type"].(string)],
	}
	if inst, ok := req["exec_inst"].([]string); ok {
		od.PostOnly, od.ReduceOnly = slices.Contains(inst, execPostOnly), slices.Contains(inst, execReduce)
	}
	od.Datetime = utils.ISO8601(od.Timestamp)
	return od, nil
}

// idArgs sets order_id, or client_oid when the ParamClientOrderId param is given.
func idArgs(args map[string]interface{}, id string) {
	if cid := utils.PopMapVal(args, banexg.ParamClientOrderId, ""); cid != "" {
		args["client_oid"] = cid
	} else {
		args["order_id"] = id
	}
}

// ackOrder builds the order of a cancel/amend acknowledgement.
func (e *Cryptocom) ackOrder(symbol, status string, ack *OrderAck, info *banexg.Info) *banexg.Order {
	return &banexg.Order{Info: info, ID: string(ack.OrderID), ClientOrderID: ack.ClientOid, Symbol: symbol, Status: status,
		Timestamp: e.MilliSeconds()}
}

// EditOrder amends price and amount of an open order (cancel and re-create on the exchange, queue priority is
// lost unless only the amount decreases); both are required. The side is fixed by the order.
func (e *Cryptocom) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if orderId == "" || amount <= 0 || price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "cryptocom EditOrder needs the order id, a positive amount and a price")
	}
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	px, err := e.PrecPrice(market, price)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID)
	if err != nil {
		return nil, err
	}
	if cid := opts.ClientOrderID; cid != "" {
		args["orig_client_oid"] = cid
	} else {
		args["order_id"] = orderId
	}
	args["new_quantity"], args["new_price"] = utils.FmtFloat(amt/amountMul(market)), utils.FmtFloat(px)
	ack, info, err := banexg.RequestItem[OrderAck](e.Exchange, "EditOrder", MethodAmendOrder, args)
	if err != nil {
		return nil, err
	}
	od := e.ackOrder(market.Symbol, banexg.OdStatusOpen, ack, info)
	od.Side, od.Amount, od.Remaining, od.Price = strings.ToLower(side), amount, amount, price
	return od, nil
}

// CancelOrder cancels an order (asynchronous: the returned status is canceling). params algoOrder=true cancels a
// trigger order created through the advanced API.
func (e *Cryptocom) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	method := MethodCancelOrder
	if utils.PopMapVal(args, banexg.ParamAlgoOrder, false) {
		method = MethodAdvCancelOrder
	}
	if _, ok := args[banexg.ParamClientOrderId]; id == "" && !ok {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	delete(args, banexg.ParamSymbol)
	idArgs(args, id)
	ack, info, err := banexg.RequestItem[OrderAck](e.Exchange, "CancelOrder", method, args)
	if err != nil {
		return nil, err
	}
	if symbol != "" {
		if m, err := e.GetMarket(symbol); err == nil {
			symbol = m.Symbol
		}
	}
	return e.ackOrder(symbol, banexg.OdStatusCanceling, ack, info), nil
}

// FetchOrder queries one order by id (or by clientOrderId param); algoOrder=true reads a trigger order.
func (e *Cryptocom) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	method := MethodGetOrderDetail
	if utils.PopMapVal(args, banexg.ParamAlgoOrder, false) {
		method = MethodAdvOrderDetail
	}
	if _, ok := args[banexg.ParamClientOrderId]; id == "" && !ok {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	delete(args, banexg.ParamSymbol)
	idArgs(args, id)
	o, info, err := banexg.RequestItem[OrderRsp](e.Exchange, "FetchOrder", method, args)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

// FetchOpenOrders lists open orders of a symbol or of all instruments (params market narrows the market type).
// Trigger orders live in the advanced API: they are included when ParamFullSnapshot is set; both endpoints are
// unpaginated, so the result is complete.
func (e *Cryptocom) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _ := args[banexg.ParamMarket].(string)
	delete(args, banexg.ParamMarket)
	snapshot := utils.PopMapVal(args, banexg.ParamFullSnapshot, false)
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		args["instrument_name"], marketType = m.ID, ""
	}
	methods := []string{MethodGetOpenOrders}
	if snapshot {
		methods = append(methods, MethodAdvOpenOrders)
	}
	var res []*banexg.Order
	for _, method := range methods {
		items, infos, err := requestList[OrderRsp](e, "FetchOpenOrders", method, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			if m := e.MarketByID(it.Instrument, ""); marketType != "" && m != nil && m.Type != marketType {
				continue
			}
			if od := e.parseOrder(it, infos[i]); od.Timestamp >= since {
				res = append(res, od)
			}
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, true, limit), nil
}

// pageHistory reads a history endpoint (newest first) backwards in windows of one day, the maximum range of a
// call, each window in pages of maxHistory rows keyed by start_time/end_time. It stops when want rows are read,
// the window reaches since, or (no since) maxDays windows were read. Rows are deduplicated by id.
func pageHistory[T any](e *Cryptocom, caller, method string, args map[string]interface{}, since int64, want int,
	tsOf func(*T) int64, idOf func(*T) string) ([]*T, []*banexg.Info, *errs.Error) {
	const maxDays = 30
	end := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds()
	}
	var rows []*T
	var infos []*banexg.Info
	seen := map[string]bool{}
	for day := 0; len(rows) < want && day < maxDays; day++ {
		start := max(since, end-dayMs)
		cursor := end
		for len(rows) < want {
			req := utils.SafeParams(args)
			req["start_time"], req["end_time"], req["limit"] = start, cursor, maxHistory
			items, itemInfos, err := requestList[T](e, caller, method, req)
			if err != nil {
				return nil, nil, err
			}
			fresh, oldest := 0, cursor
			for i, it := range items {
				oldest = min(oldest, tsOf(it))
				if id := idOf(it); !seen[id] {
					seen[id] = true
					rows, infos = append(rows, it), append(infos, itemInfos[i])
					fresh++
				}
			}
			if len(items) < maxHistory || fresh == 0 || oldest <= start {
				break
			}
			cursor = oldest + 1 // end_time is exclusive; rows sharing the millisecond are deduplicated
		}
		if since > 0 && start <= since {
			break
		}
		end = start
	}
	return rows, infos, nil
}

// wantRows is how many history rows a call reads: limit, else everything since, else one page.
func wantRows(since int64, limit int) int {
	switch {
	case limit > 0:
		return limit
	case since > 0:
		return math.MaxInt32
	}
	return maxHistory
}

// FetchOrders returns the orders of a symbol (or all instruments) ascending. The API serves a one day range per
// call; since reaches back day by day, without since the newest limit orders of the last 30 days are returned.
func (e *Cryptocom) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		args["instrument_name"] = m.ID
	}
	want := wantRows(since, limit)
	rows, infos, err := pageHistory(e, "FetchOrders", MethodGetOrderHistory, args, since, want,
		func(o *OrderRsp) int64 { return int64(o.CreateTime) }, func(o *OrderRsp) string { return string(o.OrderID) })
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(rows))
	for i, it := range rows {
		res = append(res, e.parseOrder(it, infos[i]))
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, true, limit), nil
}

// FetchMyTrades returns the fills of a symbol (or all instruments) ascending, windowed like FetchOrders.
func (e *Cryptocom) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		args["instrument_name"] = m.ID
	}
	want := wantRows(since, limit)
	rows, infos, err := pageHistory(e, banexg.ApiFetchMyTrades, MethodGetTrades, args, since, want,
		func(t *MyTradeRsp) int64 { return int64(t.CreateTime) }, func(t *MyTradeRsp) string { return string(t.TradeID) })
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.MyTrade, 0, len(rows))
	for i, it := range rows {
		res = append(res, e.parseMyTrade(it, infos[i]))
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, true, limit), nil
}
