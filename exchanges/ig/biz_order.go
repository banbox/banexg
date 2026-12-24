package ig

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// IG deals are two step: a request answers with a dealReference, and GET /confirms/{dealReference} tells
// whether the deal was accepted. confirmTries x confirmWait bounds the polling.
var (
	confirmTries = 6
	confirmWait  = 400 * time.Millisecond
	refRe        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)
)

const (
	kindPosition = "position" // the deal opened or closed positions at once
	kindWorking  = "working"  // the deal is a pending working order
)

// orderPlan is a built dealing request.
type orderPlan struct {
	method  string
	body    map[string]interface{}
	ref     string // dealReference sent by us, used to recover the result of a lost response
	working bool
	typ     string // banexg order type
	guard   *guard // reduce-only check before sending
}

type guard struct {
	epic, side string
	amount     float64
}

func newRef() string {
	return banexg.BuildHashedClientOrderID("", "ig", time.Now().UnixMilli()%1e12, true)
}

// withBody merges the dealing body into the request params carrying the account selector of args.
func withBody(args map[string]interface{}, body map[string]interface{}) map[string]interface{} {
	req := accArgs(args)
	for k, v := range body {
		req[k] = v
	}
	return req
}

func upper(side string) string { return strings.ToUpper(side) }

// roundPrice rounds a price or distance option to the market precision; 0 when not given.
func (e *IG) roundPrice(m *banexg.Market, v float64) (float64, *errs.Error) {
	if v <= 0 {
		return 0, nil
	}
	return e.PrecPrice(m, v)
}

// setPrices rounds the non-zero values into the fields of a deal body.
func (e *IG) setPrices(m *banexg.Market, body map[string]interface{}, fields map[string]float64) *errs.Error {
	for field, v := range fields {
		p, err := e.roundPrice(m, v)
		if err != nil {
			return err
		}
		if p > 0 {
			body[field] = p
		}
	}
	return nil
}

// setStops adds stop / limit levels and distances (price units) to a deal body.
func (e *IG) setStops(m *banexg.Market, o *banexg.OrderOpts, body map[string]interface{}) *errs.Error {
	return e.setPrices(m, body, map[string]float64{"stopLevel": o.StopLossPrice, "limitLevel": o.TakeProfitPrice,
		"stopDistance": o.StopLossDistance, "limitDistance": o.TakeProfitDistance})
}

// rejectOld fails on the removed param keys instead of dropping them.
func rejectOld(args map[string]interface{}) *errs.Error {
	for old, now := range map[string]string{"stopDistance": banexg.ParamStopLossDistance, "limitDistance": banexg.ParamTakeProfitDistance,
		"trailingStop": banexg.ParamTrailing, "trailingStopIncrement": banexg.ParamTrailingStep} {
		if _, ok := args[old]; ok {
			return errs.NewMsg(errs.CodeParamInvalid, "params[%s] is now params[%s]", old, now)
		}
	}
	return nil
}

// orderPlanOf builds the IG request of a banexg order.
//
//   - market orders open a deal at once (POST /positions/otc); limit / stop orders create working orders.
//   - forceOpen defaults to false (IG nets the deal against an opposite one); it is true when a stop or limit
//     is attached (IG requires it). reduceOnly forces false and is checked against the open positions first.
//   - reduceOnly with params[positionId] closes that deal (DELETE /positions/otc) with a market order of the given side.
func (e *IG) orderPlanOf(m *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (*orderPlan, *errs.Error) {
	typ, ok := odTypeIn[strings.ToLower(odType)]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "ig does not support order type %q", odType)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdReduceOnly|banexg.OrdTrigger|
		banexg.OrdSLTP|banexg.OrdSLTPDistance|banexg.OrdTrailing|banexg.OrdPosID|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	if err = rejectOld(args); err != nil {
		return nil, err
	}
	if opts.TriggerPrice > 0 && typ != odStop {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_market order, got %s", banexg.ParamTriggerPrice, odType)
	}
	if opts.TrailingStep != 0 && !opts.Trailing {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs %s", banexg.ParamTrailingStep, banexg.ParamTrailing)
	}
	if opts.TrailingDistance != 0 || opts.CallbackRate != 0 || opts.ActivationPrice != 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "ig trailing stops take %s, %s and %s", banexg.ParamTrailing,
			banexg.ParamTrailingStep, banexg.ParamStopLossDistance)
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	size, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the size precision of %s", amount, m.Symbol)
	}
	if lo := m.Limits.Amount.Min; size < lo {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum deal size %v of %s", size, lo, m.Symbol)
	}
	ref := opts.ClientOrderID
	if ref == "" {
		ref = newRef()
	} else if !refRe.MatchString(ref) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "clientOrderId %q must match %s (IG dealReference)", ref, refRe)
	}
	plan := &orderPlan{ref: ref, typ: strings.ToLower(odType), working: typ != odMarket}
	reduce, dealID, tif := opts.ReduceOnly, opts.PositionID, opts.TimeInForce
	if dealID != "" && !reduce { // without reduceOnly it would open a new deal
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs %s (closing a deal)", banexg.ParamPositionId, banexg.ParamReduceOnly)
	}
	if dealID != "" {
		if opts.StopLossPrice != 0 || opts.TakeProfitPrice != 0 || opts.StopLossDistance != 0 || opts.TakeProfitDistance != 0 || opts.Trailing {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "closing a deal takes no stop loss, take profit or trailing stop")
		}
		if plan.working {
			return nil, errs.NewMsg(errs.CodeNotSupport, "closing a deal by dealId needs a market order")
		}
		plan.method, plan.ref = MethodClosePos, "" // the close request takes no dealReference
		plan.body = map[string]interface{}{"dealId": dealID, "direction": upper(side), "size": size, "orderType": odMarket}
		return plan, e.setTif(plan.body, tif, false)
	}
	body := map[string]interface{}{"epic": m.ID, "expiry": marketExpiry(m), "direction": upper(side), "size": size,
		"currencyCode": m.Settle, "dealReference": ref}
	plan.body = body
	if err = e.setStops(m, opts, body); err != nil {
		return nil, err
	}
	hasStops := body["stopLevel"] != nil || body["stopDistance"] != nil || body["limitLevel"] != nil || body["limitDistance"] != nil
	force := hasStops
	if _, ok := args[ParamForceOpen]; ok {
		force = utils.PopMapVal(args, ParamForceOpen, false)
	}
	if reduce {
		force = false
		plan.guard = &guard{epic: m.ID, side: side, amount: size}
	}
	body["forceOpen"] = force
	body["guaranteedStop"] = utils.PopMapVal(args, ParamGuaranteedStop, false)
	if opts.Trailing {
		if plan.working {
			return nil, errs.NewMsg(errs.CodeNotSupport, "ig working orders have no trailing stop")
		}
		body["trailingStop"] = true
		if step, err := e.roundPrice(m, opts.TrailingStep); err != nil || step <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "trailing stops need params[%q] and %q", banexg.ParamTrailingStep, banexg.ParamStopLossDistance)
		} else {
			body["trailingStopIncrement"] = step
		}
	}
	if !plan.working {
		plan.method = MethodOpenPos
		body["orderType"] = odMarket
		if body["trailingStop"] == nil {
			body["trailingStop"] = false // a required field of POST /positions/otc
		}
		return plan, e.setTif(body, tif, false)
	}
	plan.method = MethodOpenWork
	lvl := cmp.Or(opts.TriggerPrice, price) // the trigger is only accepted on stop orders
	if lvl <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "%s orders need a price", odType)
	}
	if body["level"], err = e.PrecPrice(m, lvl); err != nil {
		return nil, err
	}
	body["type"] = typ
	if opts.GoodTillDate > 0 {
		body["goodTillDate"] = fmtDealTime(opts.GoodTillDate)
		if tif == "" {
			tif = banexg.TimeInForceGTD
		}
	}
	return plan, e.setTif(body, tif, true)
}

// fmtDealTime formats unix ms as the goodTillDate of a deal request.
func fmtDealTime(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006/01/02 15:04:05") }

// setTif maps a banexg time in force: market deals take IOC / FOK, working orders GTC / GTD.
func (e *IG) setTif(body map[string]interface{}, tif string, working bool) *errs.Error {
	switch {
	case working && (tif == "" || tif == banexg.TimeInForceGTC):
		body["timeInForce"] = tifGoodCancel
	case working && tif == banexg.TimeInForceGTD:
		if body["goodTillDate"] == nil {
			return errs.NewMsg(errs.CodeParamRequired, "GTD orders need params[%q]", banexg.ParamGoodTillDate)
		}
		body["timeInForce"] = tifGoodDate
	case !working && (tif == "" || tif == banexg.TimeInForceIOC):
		body["timeInForce"] = tifExecElim
	case !working && tif == banexg.TimeInForceFOK:
		body["timeInForce"] = tifFillOrKill
	default:
		return errs.NewMsg(banexg.TifCode(tif), "ig does not support timeInForce %s here", tif)
	}
	return nil
}

// reduceGuard fails unless the open deals opposite to the order cover its size (otherwise IG would open a new deal).
func (e *IG) reduceGuard(g *guard, args map[string]interface{}) *errs.Error {
	var rsp struct {
		Positions []json.RawMessage `json:"positions"`
	}
	if err := e.get(MethodPositions, accArgs(args), &rsp); err != nil {
		return err
	}
	items, _, err := utils.DecodeRows[PositionRaw](rsp.Positions)
	if err != nil {
		return err
	}
	cover := 0.0
	for _, p := range items {
		if p.Position.Dir() != g.side && p.Market.Epic == g.epic {
			cover += float64(p.Position.Size)
		}
	}
	if cover+1e-9 < g.amount {
		return errs.NewMsg(errs.CodeReduceOnlyRejected, "reduce-only %s %v exceeds the opposite exposure %v of %s", g.side, g.amount, cover, g.epic)
	}
	return nil
}

func (e *IG) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	plan, err := e.orderPlanOf(market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	if plan.guard != nil {
		if err = e.reduceGuard(plan.guard, args); err != nil {
			return nil, err
		}
	}
	send.Mark(plan.ref)
	cf, cinfo, err := e.deal(plan.method, withBody(args, plan.body), plan.ref, args)
	if err != nil {
		return nil, err
	}
	kind := kindPosition
	if plan.working {
		kind = kindWorking
	}
	e.dealKinds.Store(cf.DealReference, kind)
	e.dealKinds.Store(cf.DealID, kind)
	return e.orderFromConfirm(cf, cinfo, market.Symbol, plan.typ, plan.working)
}

// deal sends a dealing request and returns the confirmation of the dealReference it answers with. When the
// response is lost (network error, 5xx) and we sent the reference, the confirmation is looked up by it.
func (e *IG) deal(method string, req map[string]interface{}, ref string, args map[string]interface{}) (*Confirm, *banexg.Info, *errs.Error) {
	res, err := e.call(method, req)
	if err != nil {
		if ref == "" || (err.Code != errs.CodeExecutionUnknown && err.Code != errs.CodeNetFail && err.Code != errs.CodeTimeout) {
			return nil, nil, err
		}
		cf, info, cerr := e.confirm(args, ref)
		if cerr != nil {
			return nil, nil, err // not found: the outcome stays unknown
		}
		return cf, info, nil
	}
	var rsp struct {
		DealReference string `json:"dealReference"`
	}
	if err = utils.UnmarshalTo([]byte(res.Content), &rsp); err != nil {
		return nil, nil, err
	}
	if rsp.DealReference == "" {
		return nil, nil, errs.NewMsg(errs.CodeInvalidResponse, "ig %s returned no dealReference", method)
	}
	cf, info, err := e.confirm(args, rsp.DealReference)
	if err != nil {
		// the deal was accepted for processing: whatever the confirmation read failed with, its outcome is unknown
		return nil, nil, errs.NewMsg(errs.CodeExecutionUnknown, "ig deal %s is not confirmed: %s", rsp.DealReference, err.Short())
	}
	return cf, info, nil
}

// confirm polls GET /confirms/{dealReference} until the deal is confirmed.
func (e *IG) confirm(args map[string]interface{}, ref string) (*Confirm, *banexg.Info, *errs.Error) {
	for i := 0; i < confirmTries; i++ {
		res, err := e.call(MethodConfirms, accArgs(args, "dealReference", ref))
		if err == nil {
			cf, _, err := utils.DecodeItem[Confirm](json.RawMessage(res.Content))
			if err != nil {
				return nil, nil, err
			}
			return cf, info([]byte(res.Content)), nil
		}
		if err.Code != errs.CodeOrderNotFound && err.Code != errs.CodeDataNotFound {
			return nil, nil, err
		}
		time.Sleep(confirmWait * time.Duration(i+1))
	}
	return nil, nil, errs.NewMsg(errs.CodeExecutionUnknown, "ig deal %s is not confirmed yet, check it with FetchOrder", ref)
}

// orderFromConfirm converts a deal confirmation. A rejected deal becomes an error carrying the IG reason.
func (e *IG) orderFromConfirm(cf *Confirm, cinfo *banexg.Info, symbol, typ string, working bool) (*banexg.Order, *errs.Error) {
	if cf.DealStatus == dealRejected {
		return nil, reasonError(cf.Reason, "deal "+cf.DealReference)
	}
	if symbol == "" {
		symbol = e.SymbolByID(cf.Epic, "")
	}
	od := &banexg.Order{
		Info: cinfo, ID: cf.DealID, ClientOrderID: cf.DealReference, Symbol: symbol, Type: typ,
		Side: strings.ToLower(cf.Direction), Amount: float64(cf.Size), Timestamp: parseTime(cf.Date),
		StopLossPrice: float64(cf.StopLevel), TakeProfitPrice: float64(cf.LimitLevel),
	}
	od.LastUpdateTimestamp = od.Timestamp
	switch {
	case cf.Status == confirmDeleted:
		od.Status = banexg.OdStatusCanceled
	case working:
		od.Status, od.Price, od.Remaining = banexg.OdStatusOpen, float64(cf.Level), od.Amount
		if typ == banexg.OdTypeStopMarket {
			od.TriggerPrice, od.StopPrice = od.Price, od.Price
		}
	default:
		od.Status, od.Filled, od.Average, od.Price = banexg.OdStatusFilled, od.Amount, float64(cf.Level), float64(cf.Level)
		od.Cost = od.Filled * od.Average
	}
	return od, nil
}

// CancelOrder deletes a working order. Open deals are closed with CreateOrder(reduceOnly, dealId) instead.
func (e *IG) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id (dealId) required")
	}
	args := utils.SafeParams(params)
	cf, cinfo, err := e.deal(MethodDelWork, accArgs(args, "dealId", id), "", args)
	if err != nil {
		return nil, err
	}
	if cf.DealID == "" {
		cf.DealID = id
	}
	return e.orderFromConfirm(cf, cinfo, symbol, "", true)
}

// fetchWorking lists the pending working orders.
func (e *IG) fetchWorking(params map[string]interface{}) ([]*WorkingRaw, []*banexg.Info, *errs.Error) {
	var rsp struct {
		Orders []json.RawMessage `json:"workingOrders"`
	}
	if err := e.get(MethodWorking, accArgs(params), &rsp); err != nil {
		return nil, nil, err
	}
	return utils.DecodeRows[WorkingRaw](rsp.Orders)
}

func (e *IG) orderFromWorking(w *WorkingRaw, inf *banexg.Info) *banexg.Order {
	d := &w.WorkingOrderData
	od := &banexg.Order{
		Info: inf, ID: d.DealID, Symbol: e.SymbolByID(d.Epic, ""), Type: odTypeOut[d.OrderType], Side: strings.ToLower(d.Direction),
		Amount: float64(d.OrderSize), Remaining: float64(d.OrderSize), Status: banexg.OdStatusOpen,
		Timestamp: parseTime(d.CreatedDateUTC), TimeInForce: banexg.TimeInForceGTC, ExpireTime: parseTime(d.GoodTillDateISO),
	}
	od.LastUpdateTimestamp = od.Timestamp
	if d.TimeInForce == tifGoodDate {
		od.TimeInForce = banexg.TimeInForceGTD
	}
	if d.OrderType == odStop {
		od.TriggerPrice, od.StopPrice = float64(d.OrderLevel), float64(d.OrderLevel)
	} else {
		od.Price = float64(d.OrderLevel)
	}
	return od
}

// FetchOpenOrders lists the working orders, oldest first.
func (e *IG) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	items, infos, err := e.fetchWorking(params)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, w := range items {
		od := e.orderFromWorking(w, infos[i])
		if (symbol == "" || od.Symbol == symbol) && od.Timestamp >= since {
			res = append(res, od)
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// FetchOrders returns the pending working orders: IG keeps no order history on the REST API, so filled and
// cancelled orders are not listed (look a deal up by id or dealReference with FetchOrder).
func (e *IG) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.FetchOpenOrders(symbol, since, limit, params)
}

// FetchOrder finds a deal by its dealId: a pending working order, an open position (a filled market order), or
// otherwise the confirmation of a dealReference (cancelled or closed deals are only known to this process).
func (e *IG) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	items, infos, err := e.fetchWorking(params)
	if err != nil {
		return nil, err
	}
	for i, w := range items {
		if w.WorkingOrderData.DealID == id {
			return e.orderFromWorking(w, infos[i]), nil
		}
	}
	positions, err := e.FetchPositions(nil, params)
	if err != nil {
		return nil, err
	}
	for _, p := range positions {
		if p.ID == id {
			side := banexg.OdSideBuy
			if p.Side == banexg.PosSideShort {
				side = banexg.OdSideSell
			}
			return &banexg.Order{Info: p.Info, ID: id, Symbol: p.Symbol, Type: banexg.OdTypeMarket, Side: side, Status: banexg.OdStatusFilled,
				Amount: p.Contracts, Filled: p.Contracts, Average: p.EntryPrice, Price: p.EntryPrice, Cost: p.Contracts * p.EntryPrice,
				Timestamp: p.TimeStamp, LastUpdateTimestamp: p.TimeStamp}, nil
		}
	}
	cf, cinfo, err := e.confirm(params, id)
	if err != nil {
		if err.Code == errs.CodeExecutionUnknown {
			return nil, errs.NewMsg(errs.CodeOrderNotFound, "ig deal %s is neither pending nor open", id)
		}
		return nil, err
	}
	kind, _ := e.dealKinds.Load(cf.DealReference)
	if cf.Status != confirmDeleted && kind == nil {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "ig deal %s is no longer pending or open and its type is unknown", id)
	}
	return e.orderFromConfirm(cf, cinfo, symbol, "", kind == kindWorking)
}

// EditOrder amends a working order: price (level) and params stopLossPrice / takeProfitPrice / stopDistance /
// limitDistance / timeInForce / goodTillDate; unset values keep the current ones. IG cannot change the size of a
// working order (a different amount is rejected, cancel and recreate instead) nor its direction.
func (e *IG) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdTif|banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdSLTPDistance|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	if err = rejectOld(args); err != nil {
		return nil, err
	}
	items, _, err := e.fetchWorking(args)
	if err != nil {
		return nil, err
	}
	var cur *WorkingRaw
	for _, w := range items {
		if w.WorkingOrderData.DealID == orderId {
			cur = w
		}
	}
	if cur == nil {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "working order %s not found", orderId)
	}
	d := &cur.WorkingOrderData
	if amount > 0 && fmt.Sprint(amount) != fmt.Sprint(float64(d.OrderSize)) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "ig cannot change the size of a working order: cancel and recreate it")
	}
	if side != "" && !strings.EqualFold(side, d.Direction) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "ig cannot change the direction of a working order")
	}
	if opts.TriggerPrice > 0 && d.OrderType != odStop {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s applies to stop orders, order %s is %s", banexg.ParamTriggerPrice, orderId, d.OrderType)
	}
	lvl := cmp.Or(opts.TriggerPrice, price, float64(d.OrderLevel))
	body := map[string]interface{}{"type": d.OrderType, "guaranteedStop": d.GuaranteedStop}
	if body["level"], err = e.PrecPrice(market, lvl); err != nil {
		return nil, err
	}
	if err = e.setStops(market, opts, body); err != nil {
		return nil, err
	}
	if _, set := body["stopLevel"]; !set && d.StopDistance > 0 && body["stopDistance"] == nil {
		body["stopDistance"] = float64(d.StopDistance)
	}
	if _, set := body["limitLevel"]; !set && d.LimitDistance > 0 && body["limitDistance"] == nil {
		body["limitDistance"] = float64(d.LimitDistance)
	}
	tif := opts.TimeInForce
	if opts.GoodTillDate > 0 {
		body["goodTillDate"] = fmtDealTime(opts.GoodTillDate)
		tif = banexg.TimeInForceGTD
	} else if tif == "" && d.TimeInForce == tifGoodDate {
		tif = banexg.TimeInForceGTD
		body["goodTillDate"] = fmtDealTime(parseTime(d.GoodTillDateISO))
	}
	if err = e.setTif(body, tif, true); err != nil {
		return nil, err
	}
	req := withBody(args, body)
	req["dealId"] = orderId
	cf, cinfo, err := e.deal(MethodEditWork, req, "", args)
	if err != nil {
		return nil, err
	}
	if cf.DealID == "" {
		cf.DealID = orderId
	}
	return e.orderFromConfirm(cf, cinfo, market.Symbol, odTypeOut[d.OrderType], true)
}

// EditPosition changes the stop / limit of an open deal: params stopLossPrice, takeProfitPrice, guaranteedStop,
// trailingStop with stopDistance and trailingStopIncrement. Not part of a banexg capability interface.
func (e *IG) EditPosition(symbol, dealId string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdSLTP|banexg.OrdSLTPDistance|banexg.OrdTrailing)
	if err != nil {
		return nil, err
	}
	if err = rejectOld(args); err != nil {
		return nil, err
	}
	if opts.TakeProfitDistance != 0 || opts.TrailingDistance != 0 || opts.CallbackRate != 0 || opts.ActivationPrice != 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "ig positions take levels, %s and %s with %s", banexg.ParamStopLossDistance,
			banexg.ParamTrailingStep, banexg.ParamTrailing)
	}
	body := map[string]interface{}{}
	if err = e.setPrices(market, body, map[string]float64{"stopLevel": opts.StopLossPrice, "limitLevel": opts.TakeProfitPrice,
		"trailingStopDistance": opts.StopLossDistance, "trailingStopIncrement": opts.TrailingStep}); err != nil {
		return nil, err
	}
	if v := utils.PopMapVal(args, ParamGuaranteedStop, false); v {
		body["guaranteedStop"] = true
	}
	if opts.Trailing {
		body["trailingStop"] = true
	}
	if len(body) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "nothing to change: set stopLossPrice / takeProfitPrice / trailingStop")
	}
	req := withBody(args, body)
	req["dealId"] = dealId
	cf, cinfo, err := e.deal(MethodEditPos, req, "", args)
	if err != nil {
		return nil, err
	}
	if cf.DealID == "" {
		cf.DealID = dealId
	}
	return e.orderFromConfirm(cf, cinfo, market.Symbol, banexg.OdTypeMarket, false)
}
