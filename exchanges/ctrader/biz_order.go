package ctrader

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// plan is a validated NewOrderReq.
type plan struct {
	body     map[string]interface{}
	market   bool    // fills immediately: wait for the fill, not for the acceptance
	sl, tp   float64 // protection to attach after a market fill (absolute SL/TP are not accepted on market orders)
	trailing bool    // the protection stop trails
}

// planOrder builds the NewOrderReq of an entry order.
//
//   - market: MARKET; with params[slippage] (ratio) or [slippageInPoints] and a price (the base price) MARKET_RANGE.
//   - limit: LIMIT at price.
//   - stop_market: STOP at price (or params[triggerPrice]).
//   - stop_limit: STOP_LIMIT with stop price params[triggerPrice] and limit price `price`: the limit is expressed as a
//     slippage distance in points (1 point = 10^-digits) from the stop price, params[slippageInPoints] sets it directly.
//
// stopLossPrice, takeProfitPrice and trailing attach protection. posID attaches a pending order to a position.
func (e *CTrader) planOrder(m *banexg.Market, odType, side string, amount, price float64, posID int64, reduce bool, args map[string]interface{}) (*plan, *errs.Error) {
	odType = strings.ToLower(odType)
	// TRADE triggers on the quote the order fills at (ask for a buy), OPPOSITE on the other one
	same, other := banexg.TriggerByAsk, banexg.TriggerByBid
	if strings.EqualFold(side, banexg.OdSideSell) {
		same, other = other, same
	}
	trigBy, err := banexg.PopTriggerBy(args, map[string]string{same: "TRADE", other: "OPPOSITE"})
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdTrigger|banexg.OrdSLTP|
		banexg.OrdTrailing|banexg.OrdGTD|banexg.OrdSlippage|banexg.OrdTag|banexg.OrdComment)
	if err != nil {
		return nil, err
	}
	if err = onlyTrailingFlag(opts, args); err != nil {
		return nil, err
	}
	var sd int
	switch strings.ToLower(side) {
	case banexg.OdSideBuy:
		sd = sideBuy
	case banexg.OdSideSell:
		sd = sideSell
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	if reduce && posID == 0 && odType != banexg.OdTypeMarket {
		return nil, errs.NewMsg(errs.CodeNotSupport, "reduceOnly on %s orders needs params[%q]", odType, banexg.ParamPositionId)
	}
	sym, err := symOf(m)
	if err != nil {
		return nil, err
	}
	amt, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if amt <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the volume step of %s", amount, m.Symbol)
	}
	p := func(v float64) (float64, *errs.Error) { return e.PrecPrice(m, v) }
	body := map[string]interface{}{"symbolId": marketID(m), "tradeSide": sd, "volume": toVol(amt)}
	pl := &plan{body: body}
	trigger := opts.TriggerPrice
	if trigger > 0 && (odType == banexg.OdTypeMarket || odType == banexg.OdTypeLimit) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market or stop_limit order, got %s", banexg.ParamTriggerPrice, odType)
	}
	slip := int64(utils.PopMapVal(args, ParamSlippageInPoints, 0.0))
	if slip <= 0 && opts.Slippage > 0 {
		if odType != banexg.OdTypeMarket && odType != banexg.OdTypeStopLimit {
			return nil, errs.NewMsg(errs.CodeNotSupport, "%s applies to market and stop_limit orders", banexg.ParamSlippage)
		}
		ref := price // the base price of a market order, the stop price of a stop limit
		if odType == banexg.OdTypeStopLimit && trigger > 0 {
			ref = trigger
		}
		if slip = int64(math.Round(opts.Slippage * ref * math.Pow10(sym.Digits))); slip <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "%s needs a price", banexg.ParamSlippage)
		}
	}
	need := func(v float64, what string) *errs.Error {
		if v <= 0 {
			return errs.NewMsg(errs.CodeParamRequired, "%s orders need %s", odType, what)
		}
		return nil
	}
	switch odType {
	case banexg.OdTypeMarket:
		body["orderType"], pl.market = otMarket, true
		if slip > 0 {
			if err = need(price, "a price (the base price of the slippage range)"); err != nil {
				return nil, err
			}
			body["orderType"], body["slippageInPoints"] = otMarketRange, slip
			if body["baseSlippagePrice"], err = p(price); err != nil {
				return nil, err
			}
		}
	case banexg.OdTypeLimit:
		if err = need(price, "a price"); err != nil {
			return nil, err
		}
		body["orderType"] = otLimit
		if body["limitPrice"], err = p(price); err != nil {
			return nil, err
		}
	case banexg.OdTypeStopMarket:
		price = cmp.Or(trigger, price)
		if err = need(price, "a price"); err != nil {
			return nil, err
		}
		body["orderType"] = otStop
		if body["stopPrice"], err = p(price); err != nil {
			return nil, err
		}
	case banexg.OdTypeStopLimit:
		stop := trigger
		if stop <= 0 && slip > 0 {
			stop = price // price is the stop price when the slippage is given explicitly
		} else if trigger > 0 && price > 0 {
			if slip > 0 {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "stop_limit takes a limit price or a slippage, not both")
			}
			if slip, err = limitPoints(sd, trigger, price, sym.Digits); err != nil {
				return nil, err
			}
		}
		if err = need(stop, "params[triggerPrice] (the stop price)"); err != nil {
			return nil, err
		}
		if slip <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "stop orders need a limit price or params[%q]", ParamSlippageInPoints)
		}
		body["orderType"], body["slippageInPoints"] = otStopLimit, slip
		if body["stopPrice"], err = p(stop); err != nil {
			return nil, err
		}
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "ctrader does not support order type %q", odType)
	}
	if body["orderType"] != otMarket && body["orderType"] != otMarketRange && posID > 0 {
		body["positionId"] = posID
	}
	if v := cmp.Or(trigBy, strings.ToUpper(utils.PopMapVal(args, ParamStopTrigger, ""))); v != "" {
		n, ok := triggerIn[v]
		if !ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid %s %q", ParamStopTrigger, v)
		}
		body["stopTriggerMethod"] = n
	}
	if err = fillTif(body, pl.market, opts.TimeInForce, opts.GoodTillDate); err != nil {
		return nil, err
	}
	sl, tp, trailing := opts.StopLossPrice, opts.TakeProfitPrice, opts.Trailing
	if trailing && sl <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "%s needs %s", banexg.ParamTrailing, banexg.ParamStopLossPrice)
	}
	if pl.market {
		pl.sl, pl.tp, pl.trailing = sl, tp, trailing
	} else {
		if sl > 0 {
			if body["stopLoss"], err = p(sl); err != nil {
				return nil, err
			}
			body["trailingStopLoss"] = trailing
		}
		if tp > 0 {
			if body["takeProfit"], err = p(tp); err != nil {
				return nil, err
			}
		}
	}
	for field, v := range map[string]string{"clientOrderId": opts.ClientOrderID, "label": opts.Tag, "comment": opts.Comment} {
		if v != "" {
			body[field] = v
		}
	}
	return pl, nil
}

// onlyTrailingFlag rejects trailing settings cTrader has no field for: a stop loss either trails or not.
func onlyTrailingFlag(o *banexg.OrderOpts, args map[string]interface{}) *errs.Error {
	if _, ok := args["trailingStop"]; ok {
		return errs.NewMsg(errs.CodeParamInvalid, "params[trailingStop] is now params[%s]", banexg.ParamTrailing)
	}
	if o.TrailingDistance != 0 || o.CallbackRate != 0 || o.TrailingStep != 0 || o.ActivationPrice != 0 {
		return errs.NewMsg(errs.CodeNotSupport, "ctrader trailing stops only take %s with %s", banexg.ParamTrailing, banexg.ParamStopLossPrice)
	}
	return nil
}

// limitPoints expresses the limit of a stop limit order as the distance cTrader takes: beyond the stop, that is
// above it for a buy and below it for a sell. A limit on the other side cannot be expressed.
func limitPoints(side int, stop, limit float64, digits int) (int64, *errs.Error) {
	diff := limit - stop
	if side == sideSell {
		diff = -diff
	}
	points := int64(math.Round(diff * math.Pow10(digits)))
	if points < 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "stop_limit price %v is on the wrong side of the stop %v", limit, stop)
	}
	return points, nil
}

// fillTif sets timeInForce and expirationTimestamp. Market orders accept IOC, FOK and MOO (market on open).
func fillTif(body map[string]interface{}, isMarket bool, tif string, gtd int64) *errs.Error {
	if gtd > 0 {
		body["expirationTimestamp"] = gtd
		if tif == "" {
			tif = banexg.TimeInForceGTD
		}
	}
	if tif == "" {
		return nil
	}
	if tif == banexg.TimeInForceGTX || tif == banexg.TimeInForcePO {
		return errs.NewMsg(errs.CodeNotSupport, "ctrader has no post-only orders")
	}
	v, ok := tifIn[tif]
	if !ok {
		return errs.NewMsg(banexg.TifCode(tif), "invalid time in force %q", tif)
	}
	if isMarket && v != tifIOC && v != tifFOK && v != tifMOO {
		return errs.NewMsg(errs.CodeParamInvalid, "market orders accept IOC, FOK or MOO, got %s", tif)
	}
	if v == tifGTD && gtd <= 0 {
		return errs.NewMsg(errs.CodeParamRequired, "GTD orders need params[%q]", banexg.ParamGoodTillDate)
	}
	body["timeInForce"] = v
	return nil
}

// trade sends a trading request and collects the execution events answering it until done reports the end.
// A timeout or a lost connection means the outcome is unknown.
func (s *sess) trade(typ int, body map[string]interface{}, done func(*ExecEvent) bool) ([]*ExecEvent, []*banexg.Info, *errs.Error) {
	if err := s.e.CheckNoTrade(s.acc, "ctrader trade"); err != nil { // orders do not pass Sign, so the read-only check lives here
		return nil, nil, err
	}
	if err := s.ensure(); err != nil {
		return nil, nil, err
	}
	body["ctidTraderAccountId"] = s.ctidID()
	var evs []*ExecEvent
	var raws []*banexg.Info
	err := s.rpc(typ, body, func(f *Frame) (bool, *errs.Error) {
		if f.PayloadType != ptExecEvent {
			return false, nil
		}
		ev, raw, err := utils.DecodeItem[ExecEvent](f.Payload)
		if err != nil {
			return false, err
		}
		evs, raws = append(evs, ev), append(raws, raw)
		if t := int(ev.ExecutionType); t == exOrderRejected || t == exCancelRejected {
			return true, apiError(ev.ErrorCode, "request rejected")
		}
		return done(ev), nil
	})
	if err != nil && (err.Code == errs.CodeTimeout || err.Code == errs.CodeNetFail) {
		err = errs.NewMsg(errs.CodeExecutionUnknown, "no execution result for request %d: %s", typ, err.Message())
	}
	return evs, raws, err
}

func isTerminal(ev *ExecEvent) bool {
	switch int(ev.ExecutionType) {
	case exOrderFilled, exOrderCancelled, exOrderExpired:
		return true
	}
	return false
}

func isType(types ...int) func(*ExecEvent) bool {
	return func(ev *ExecEvent) bool { return slices.Contains(types, int(ev.ExecutionType)) }
}

// result turns the events of one request into an order: the last order state plus the commission of all deals.
func (e *CTrader) result(evs []*ExecEvent, raws []*banexg.Info, info *accInfo) *banexg.Order {
	var od *banexg.Order
	var fee float64
	for i, ev := range evs {
		if ev.Order != nil {
			od = e.parseOrder(ev.Order, raws[i])
		}
		if ev.Deal != nil {
			fee += math.Abs(money(ev.Deal.Commission, max(ev.Deal.MoneyDigits, info.moneyDigits)))
			if od != nil {
				od.LastTradeTimestamp = ev.Deal.ExecutionTimestamp
			}
		}
	}
	if od != nil && fee > 0 {
		od.Fee = &banexg.Fee{Currency: info.ccy, Cost: fee}
	}
	return od
}

func (e *CTrader) cachedInfo(s *sess) (*accInfo, *errs.Error) {
	s.mu.Lock()
	info := s.info
	s.mu.Unlock()
	if info != nil {
		return info, nil
	}
	info, _, err := s.accountInfo()
	return info, err
}

// CreateOrder places an order. See planOrder for entry orders. Closing positions (hedged accounts hold many):
//
//   - market + params[positionId]: close that position (ClosePositionReq); amount is the volume to close
//     (partial), amount <= 0 closes it completely. side must be opposite to the position.
//   - market + reduceOnly without positionId: close positions of the symbol opposite to side, oldest first
//     (FIFO) until amount is used up; amount <= 0 closes all of them. The result merges the closing orders.
//   - limit/stop + params[positionId]: a pending order attached to the position (closes it when filled).
//   - stop_market / take_profit_market + params[positionId]: set the stop loss / take profit price of the position
//     (price = new level, the other level is kept); params[trailing] makes a stop loss trail.
//
// Without positionId and reduceOnly a market order opens a new position (netted accounts net automatically).
// The stop loss / take profit of a market order is attached right after the fill; if that step fails the filled
// order is returned together with the error.
func (e *CTrader) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	info, err := e.cachedInfo(s)
	if err != nil {
		return nil, err
	}
	var posID int64 // picks the path, whose options are parsed there; a bad id must not open a new position
	if v, ok := args[banexg.ParamPositionId]; ok {
		if posID, ok = utils.Coerce[int64](v); !ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s should be an integer, got %v", banexg.ParamPositionId, v)
		}
		delete(args, banexg.ParamPositionId)
	}
	reduce := utils.PopMapVal(args, banexg.ParamReduceOnly, false)
	typ := strings.ToLower(odType)
	switch {
	case typ == banexg.OdTypeStopMarket && posID > 0 || typ == banexg.OdTypeTakeProfitMarket:
		send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
		return e.protectOrder(s, info, m, typ, price, posID, args)
	case typ == banexg.OdTypeMarket && (posID > 0 || reduce):
		// ClosePositionReq has no order fields: the ids and the time in force are accepted and not sent
		if _, err = e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdTag|banexg.OrdComment); err != nil {
			return nil, err
		}
		send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
		return e.closeOrders(s, info, m, side, amount, posID)
	}
	pl, err := e.planOrder(m, odType, side, amount, price, posID, reduce, args)
	if err != nil {
		return nil, err
	}
	done := isType(exOrderAccepted)
	if pl.market {
		done = isTerminal
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	evs, raws, err := s.trade(ptNewOrderReq, pl.body, done)
	if err != nil {
		return nil, err
	}
	od := e.result(evs, raws, info)
	if od == nil {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "order response has no order")
	}
	if pl.sl > 0 || pl.tp > 0 {
		if id := positionOf(evs); id > 0 && od.Status == banexg.OdStatusFilled {
			sl, tp := pl.sl, pl.tp
			if err = e.amendProtect(s, m, id, sl, tp, pl.trailing); err != nil {
				return od, err
			}
			od.StopLossPrice, od.TakeProfitPrice = sl, tp
		} else {
			return od, errs.NewMsg(errs.CodeOrderRejected, "order %s did not fill, stop loss / take profit not attached", od.ID)
		}
	}
	return od, nil
}

func positionOf(evs []*ExecEvent) int64 {
	for _, ev := range slices.Backward(evs) {
		if ev.Position != nil {
			return ev.Position.PositionID
		}
		if ev.Order != nil && ev.Order.PositionID > 0 {
			return ev.Order.PositionID
		}
	}
	return 0
}

// amendProtect sets the absolute stop loss / take profit of a position (0 leaves a level unset).
func (e *CTrader) amendProtect(s *sess, m *banexg.Market, posID int64, sl, tp float64, trailing bool) *errs.Error {
	body := map[string]interface{}{"positionId": posID}
	for key, v := range map[string]float64{"stopLoss": sl, "takeProfit": tp} {
		if v > 0 {
			pv, err := e.PrecPrice(m, v)
			if err != nil {
				return err
			}
			body[key] = pv
		}
	}
	if trailing {
		body["trailingStopLoss"] = true
	}
	_, _, err := s.trade(ptAmendSLTPReq, body, func(ev *ExecEvent) bool { return true })
	return err
}

// protectOrder implements stop_market / take_profit_market orders as position protection.
func (e *CTrader) protectOrder(s *sess, info *accInfo, m *banexg.Market, typ string, price float64, posID int64, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	if posID <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "%s orders need params[%q]", typ, banexg.ParamPositionId)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdTrigger|banexg.OrdTrailing|
		banexg.OrdTag|banexg.OrdComment)
	if err != nil {
		return nil, err
	}
	if err = onlyTrailingFlag(opts, args); err != nil {
		return nil, err
	}
	price = cmp.Or(opts.TriggerPrice, price)
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "%s orders need a price", typ)
	}
	pos, _, _, _, err := s.reconcile()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(pos, func(p *Position) bool { return p.PositionID == posID })
	if i < 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "position %d not found", posID)
	}
	sl, tp := pos[i].StopLoss, pos[i].TakeProfit
	od := &banexg.Order{ID: itoa(posID), Symbol: m.Symbol, Type: typ, Status: banexg.OdStatusOpen, ReduceOnly: true,
		Timestamp: e.MilliSeconds(), Info: banexg.InfoOf(map[string]interface{}{"positionId": posID})}
	od.Side = banexg.OdSideSell
	if int(pos[i].TradeData.TradeSide) == sideSell {
		od.Side = banexg.OdSideBuy
	}
	od.Amount = vol(pos[i].TradeData.Volume)
	if typ == banexg.OdTypeStopMarket {
		sl, od.StopLossPrice = price, price
	} else {
		tp, od.TakeProfitPrice = price, price
	}
	od.TriggerPrice = price
	if err = e.amendProtect(s, m, posID, sl, tp, opts.Trailing || pos[i].Trailing && typ != banexg.OdTypeStopMarket); err != nil {
		return nil, err
	}
	return od, nil
}

// closeOrders closes positions with market orders (see CreateOrder) and merges the results.
func (e *CTrader) closeOrders(s *sess, info *accInfo, m *banexg.Market, side string, amount float64, posID int64) (*banexg.Order, *errs.Error) {
	var want int
	switch strings.ToLower(side) {
	case banexg.OdSideBuy:
		want = sideSell // a buy closes short positions
	case banexg.OdSideSell:
		want = sideBuy
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	pos, _, _, _, err := s.reconcile()
	if err != nil {
		return nil, err
	}
	var cands []*Position
	for _, p := range pos {
		if p.TradeData.SymbolID == marketID(m) && int(p.TradeData.TradeSide) == want && (posID == 0 || p.PositionID == posID) {
			cands = append(cands, p)
		}
	}
	if len(cands) == 0 {
		return nil, errs.NewMsg(errs.CodeReduceOnlyRejected, "no position to close for %s %s (position %d)", side, m.Symbol, posID)
	}
	slices.SortStableFunc(cands, func(a, b *Position) int { return int(a.TradeData.OpenTimestamp - b.TradeData.OpenTimestamp) })
	left := int64(math.MaxInt64)
	if amount > 0 {
		amt, err := e.PrecAmount(m, amount)
		if err != nil {
			return nil, err
		}
		if left = toVol(amt); left <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the volume step of %s", amount, m.Symbol)
		}
	}
	var orders []*banexg.Order
	for _, p := range cands {
		v := min(p.TradeData.Volume, left)
		evs, raws, err := s.trade(ptCloseReq, map[string]interface{}{"positionId": p.PositionID, "volume": v}, isTerminal)
		if err != nil {
			if len(orders) == 0 {
				return nil, err
			}
			break // earlier closes already executed: report them
		}
		if od := e.result(evs, raws, info); od != nil {
			orders = append(orders, od)
		}
		if left -= v; left <= 0 {
			break
		}
	}
	if len(orders) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "close response has no order")
	}
	return mergeOrders(orders, amount), nil
}

// mergeOrders combines the closing orders of one request: first order id, summed fills, volume weighted price.
func mergeOrders(orders []*banexg.Order, amount float64) *banexg.Order {
	if len(orders) == 1 {
		return orders[0]
	}
	res := *orders[0]
	res.Filled, res.Cost, res.Fee = 0, 0, nil
	var fee float64
	ids := make([]string, len(orders))
	for i, od := range orders {
		ids[i] = od.ID
		res.Filled += od.Filled
		res.Cost += od.Filled * od.Average
		res.LastUpdateTimestamp = max(res.LastUpdateTimestamp, od.LastUpdateTimestamp)
		res.LastTradeTimestamp = max(res.LastTradeTimestamp, od.LastTradeTimestamp)
		if od.Fee != nil {
			fee += od.Fee.Cost
			res.Fee = &banexg.Fee{Currency: od.Fee.Currency}
		}
	}
	if res.Fee != nil {
		res.Fee.Cost = fee
	}
	if res.Filled > 0 {
		res.Average = res.Cost / res.Filled
	}
	res.Amount = max(amount, res.Filled)
	res.Remaining = max(res.Amount-res.Filled, 0)
	res.Status = banexg.OdStatusFilled
	res.Info = banexg.InfoOf(map[string]interface{}{"orders": ids})
	return &res
}

func orderID(id string, args map[string]interface{}) (int64, *errs.Error) {
	var n int64
	if id != "" {
		n = utils.PopMapVal(map[string]interface{}{"id": id}, "id", int64(0))
	}
	if n <= 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "invalid order id %q", id)
	}
	return n, nil
}

// CancelOrder cancels a pending order by id.
func (e *CTrader) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	oid, err := orderID(id, args)
	if err != nil {
		return nil, err
	}
	info, err := e.cachedInfo(s)
	if err != nil {
		return nil, err
	}
	evs, raws, err := s.trade(ptCancelReq, map[string]interface{}{"orderId": oid}, isType(exOrderCancelled))
	if err != nil {
		return nil, err
	}
	od := e.result(evs, raws, info)
	if od == nil {
		od = &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceled}
	}
	return od, nil
}

// EditOrder amends a pending order: amount (volume), price (limit price of LIMIT, stop price of STOP orders;
// params[triggerPrice] overrides for stop orders, and with it price is the limit of a STOP_LIMIT), params stopLossPrice, takeProfitPrice, trailing,
// goodTillDate and slippageInPoints. Zero values keep the current setting.
func (e *CTrader) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	oid, err := orderID(orderId, args)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdTrailing|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	if err = onlyTrailingFlag(opts, args); err != nil {
		return nil, err
	}
	info, err := e.cachedInfo(s)
	if err != nil {
		return nil, err
	}
	var cur struct {
		Order Order `json:"order"`
	}
	if err = s.call(ptOrderDetails, map[string]interface{}{"orderId": oid}, &cur); err != nil {
		return nil, err
	}
	body := map[string]interface{}{"orderId": oid}
	if amount > 0 {
		amt, err := e.PrecAmount(m, amount)
		if err != nil {
			return nil, err
		}
		body["volume"] = toVol(amt)
	}
	trigger := opts.TriggerPrice
	setPrice := func(key string, v float64) *errs.Error {
		if v <= 0 {
			return nil
		}
		pv, err := e.PrecPrice(m, v)
		body[key] = pv
		return err
	}
	slip := int64(utils.PopMapVal(args, ParamSlippageInPoints, 0.0))
	switch typ := int(cur.Order.OrderType); {
	case typ != otStop && typ != otStopLimit:
		if trigger > 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s applies to stop orders only", banexg.ParamTriggerPrice)
		}
		if typ == otLimit {
			err = setPrice("limitPrice", price)
		}
	case typ == otStopLimit && trigger > 0 && price > 0: // price is the new limit, as in CreateOrder
		if slip > 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "stop_limit takes a limit price or a slippage, not both")
		}
		sym, err_ := symOf(m)
		if err_ != nil {
			return nil, err_
		}
		if slip, err = limitPoints(int(cur.Order.TradeData.TradeSide), trigger, price, sym.Digits); err == nil {
			err = setPrice("stopPrice", trigger)
		}
	default:
		err = setPrice("stopPrice", cmp.Or(trigger, price))
	}
	if err != nil {
		return nil, err
	}
	if err = setPrice("stopLoss", opts.StopLossPrice); err != nil {
		return nil, err
	}
	if err = setPrice("takeProfit", opts.TakeProfitPrice); err != nil {
		return nil, err
	}
	if opts.Trailing {
		body["trailingStopLoss"] = true
	}
	if slip > 0 {
		body["slippageInPoints"] = slip
	}
	if v := opts.GoodTillDate; v > 0 {
		body["expirationTimestamp"] = v
	}
	evs, raws, err := s.trade(ptAmendOrderReq, body, isType(exOrderReplaced))
	if err != nil {
		return nil, err
	}
	od := e.result(evs, raws, info)
	if od == nil {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "amend response has no order")
	}
	return od, nil
}

// parseOrder converts a cTrader order. ReduceOnly marks closing orders; protection orders of a position
// (STOP_LOSS_TAKE_PROFIT) become stop_market / take_profit_market orders. Info carries the positionId.
func (e *CTrader) parseOrder(o *Order, raw *banexg.Info) *banexg.Order {
	td := &o.TradeData
	od := &banexg.Order{
		Info: raw, ID: itoa(o.OrderID), ClientOrderID: o.ClientOrderID,
		Timestamp:           max(td.OpenTimestamp, 0),
		LastUpdateTimestamp: o.UtcLastUpdate,
		Symbol:              e.symbolOf(td.SymbolID),
		Type:                odTypeOut[int(o.OrderType)],
		TimeInForce:         tifOut[int(o.TimeInForce)],
		ExpireTime:          o.ExpirationTimestamp,
		Side:                banexg.OdSideBuy,
		Amount:              vol(td.Volume),
		Filled:              vol(o.ExecutedVolume),
		Average:             o.ExecutionPrice,
		Price:               o.LimitPrice,
		StopLossPrice:       o.StopLoss,
		TakeProfitPrice:     o.TakeProfit,
		ReduceOnly:          o.ClosingOrder,
		Status:              banexg.OdStatusOpen,
	}
	if od.Timestamp == 0 {
		od.Timestamp = o.UtcLastUpdate
	}
	if int(td.TradeSide) == sideSell {
		od.Side = banexg.OdSideSell
	}
	switch int(o.OrderType) {
	case otStop, otStopLimit:
		od.TriggerPrice, od.StopPrice = o.StopPrice, o.StopPrice
	case otProtect:
		od.ReduceOnly = true
		if o.StopPrice > 0 {
			od.Type, od.TriggerPrice, od.StopLossPrice = banexg.OdTypeStopMarket, o.StopPrice, o.StopPrice
		} else {
			od.Type, od.TriggerPrice, od.TakeProfitPrice = banexg.OdTypeTakeProfitMarket, o.LimitPrice, o.LimitPrice
		}
	}
	od.Cost = od.Filled * od.Average
	od.Remaining = max(od.Amount-od.Filled, 0)
	switch int(o.OrderStatus) {
	case osFilled:
		od.Status, od.Remaining = banexg.OdStatusFilled, 0
	case osRejected:
		od.Status = banexg.OdStatusRejected
	case osExpired:
		od.Status = banexg.OdStatusExpired
	case osCancelled:
		od.Status = banexg.OdStatusCanceled
	default:
		if od.Filled > 0 {
			od.Status = banexg.OdStatusPartFilled
		}
	}
	if o.PositionID > 0 {
		merged := map[string]interface{}{}
		for k, v := range od.Info.Map() {
			merged[k] = v
		}
		merged["positionId"] = o.PositionID
		od.Info = banexg.InfoOf(merged)
	}
	return od
}

// FetchOrder reads one order by id (any state) with the commission of its deals.
func (e *CTrader) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	oid, err := orderID(id, args)
	if err != nil {
		return nil, err
	}
	info, err := e.cachedInfo(s)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Order json.RawMessage `json:"order"`
		Deal  []Deal          `json:"deal"`
	}
	if err = s.call(ptOrderDetails, map[string]interface{}{"orderId": oid}, &rsp); err != nil {
		return nil, err
	}
	o, raw, err := utils.DecodeItem[Order](rsp.Order)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(o, raw)
	var fee float64
	for _, d := range rsp.Deal {
		fee += math.Abs(money(d.Commission, max(d.MoneyDigits, info.moneyDigits)))
		od.LastTradeTimestamp = max(od.LastTradeTimestamp, d.ExecutionTimestamp)
	}
	if fee > 0 {
		od.Fee = &banexg.Fee{Currency: info.ccy, Cost: fee}
	}
	return od, nil
}

// FetchOrders lists the orders of a symbol (any state) ascending by id. Without since the newest `limit` orders
// of the last 7 days are returned.
func (e *CTrader) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	to := int64(utils.PopMapVal(args, banexg.ParamUntil, 0.0))
	if to <= 0 {
		to = e.MilliSeconds()
	}
	from := since
	if from <= 0 {
		from = to - 7*24*int64(time.Hour/time.Millisecond)
	}
	var rsp struct {
		Order []json.RawMessage `json:"order"`
	}
	if err = s.call(ptOrderListReq, map[string]interface{}{"fromTimestamp": from, "toTimestamp": to}, &rsp); err != nil {
		return nil, err
	}
	items, raws, err := utils.DecodeRows[Order](rsp.Order)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, o := range items {
		if o.TradeData.SymbolID == marketID(m) {
			res = append(res, e.parseOrder(o, raws[i]))
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, since <= 0, limit), nil
}

// FetchOpenOrders lists pending orders (the result is always complete), ascending by id.
func (e *CTrader) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var market *banexg.Market
	if symbol != "" {
		var err *errs.Error
		if market, err = e.GetMarket(symbol); err != nil {
			return nil, err
		}
	}
	s, err := e.sessOf(params)
	if err != nil {
		return nil, err
	}
	_, _, ods, raws, err := s.reconcile()
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, o := range ods {
		od := e.parseOrder(o, raws[i])
		if (market == nil || o.TradeData.SymbolID == marketID(market)) && od.Timestamp >= since {
			res = append(res, od)
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, false, limit), nil
}
