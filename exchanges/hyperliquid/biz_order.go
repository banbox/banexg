package hyperliquid

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var orderTypes = []string{banexg.OdTypeMarket, banexg.OdTypeLimit, banexg.OdTypeStopMarket, banexg.OdTypeStopLimit,
	banexg.OdTypeTakeProfitMarket, banexg.OdTypeTakeProfitLimit}

// triggerTypes maps tpsl + isMarket to the unified order type.
var triggerTypes = map[string]string{
	"sltrue": banexg.OdTypeStopMarket, "slfalse": banexg.OdTypeStopLimit,
	"tptrue": banexg.OdTypeTakeProfitMarket, "tpfalse": banexg.OdTypeTakeProfitLimit,
}

// buildOrder converts a unified order request to the wire order spec (see CreateOrder in Exchange.Spec).
// Market orders and trigger-market orders are limit orders priced through the slippage band, as the SDK does.
func (e *Hyperliquid) buildOrder(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (*orderSpec, *errs.Error) {
	if !slices.Contains(orderTypes, odType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "unsupported order type: %q", odType)
	}
	_, hasSlippage := args[banexg.ParamSlippage]
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTifDefault|banexg.OrdPostOnly|
		banexg.OrdReduceOnly|banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdSlippage)
	if err != nil {
		return nil, err
	}
	amount, err = e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	if amount <= 0 {
		return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount is below the size step of %s", market.Symbol)
	}
	spec := &orderSpec{asset: marketAsset(market), isBuy: side == banexg.OdSideBuy, amt: amount,
		reduceOnly: opts.ReduceOnly, cloid: opts.ClientOrderID}
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %q", side)
	}
	if spec.cloid != "" && !validCloid(spec.cloid) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "client order id must be 0x followed by 32 hex chars, got %q", spec.cloid)
	}
	slippage := defSlippage
	if hasSlippage {
		slippage = opts.Slippage
	}
	var ok bool
	if spec.tif, ok = tifMap[opts.TimeInForce]; !ok {
		return nil, errs.NewMsg(banexg.TifCode(opts.TimeInForce), "unsupported time in force %q, expect GTC/IOC/PO", opts.TimeInForce)
	}
	if opts.PostOnly {
		spec.tif = "Alo"
	}
	// trigger orders: tp/sl from explicit params or from the order type
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	if opts.TriggerPrice > 0 && !banexg.IsTriggerOrder(odType) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a stop_* or take_profit_* order type, got %s", banexg.ParamTriggerPrice, odType)
	}
	trigger, isTP, err := opts.OneTrigger(odType)
	if err != nil {
		return nil, err
	}
	if trigger > 0 {
		spec.tpsl = "sl"
		if isTP {
			spec.tpsl = "tp"
		}
	}
	isMarket := banexg.IsMarketOrder(odType)
	if opts.PostOnly && (isMarket || spec.tpsl != "") {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly only applies to resting limit orders")
	}
	if spec.tpsl != "" {
		spec.trigPx, _ = e.PrecPrice(market, trigger)
		spec.trigMarket = isMarket
		spec.tif = ""
		if isMarket {
			price = trigger
		}
	} else if odType == banexg.OdTypeMarket {
		spec.tif = "Ioc"
	}
	if isMarket {
		ref := price
		if ref <= 0 {
			mids, err := e.fetchMids(market.Type)
			if err != nil {
				return nil, err
			}
			if ref = mids[market.Symbol]; ref <= 0 {
				return nil, errs.NewMsg(errs.CodeDataNotFound, "no mid price for %s", market.Symbol)
			}
		}
		if spec.isBuy {
			price = ref * (1 + slippage)
		} else {
			price = ref * (1 - slippage)
		}
	}
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price required for %s order", odType)
	}
	spec.price, _ = e.PrecPrice(market, price)
	if market.Spot && spec.reduceOnly {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "reduceOnly is not supported for spot orders")
	}
	return spec, nil
}

func (e *Hyperliquid) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	spec, err := e.buildOrder(market, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	wire, werr := spec.wire()
	if werr != nil {
		return nil, errs.New(errs.CodeParamInvalid, werr)
	}
	grouping := utils.PopMapVal(args, ParamGrouping, "na")
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	rsp, err := e.postAction(orderAction([]interface{}{wire}, grouping), args)
	if err != nil {
		return nil, err
	}
	res, err := firstResult(rsp)
	if err != nil {
		return nil, err
	}
	od := e.orderFromResult(market, spec, res, e.MilliSeconds())
	if odType == banexg.OdTypeMarket && spec.trigPx == 0 {
		od.Type = banexg.OdTypeMarket
	}
	return od, nil
}

// orderFromResult builds the unified order from the immediate response of an order/modify action.
func (e *Hyperliquid) orderFromResult(market *banexg.Market, spec *orderSpec, res *orderResult, now int64) *banexg.Order {
	od := &banexg.Order{
		ClientOrderID: spec.cloid, Symbol: market.Symbol, Side: sideOf(spec.isBuy), Type: banexg.OdTypeLimit, Price: spec.price,
		Amount: spec.amt, Remaining: spec.amt, Timestamp: now, PositionSide: banexg.PosSideBoth, LastUpdateTimestamp: now, ReduceOnly: spec.reduceOnly,
		PostOnly: spec.tif == "Alo", Status: banexg.OdStatusOpen,
	}
	switch spec.tif {
	case "Gtc", "Ioc":
		od.TimeInForce = strings.ToUpper(spec.tif)
	case "Alo":
		od.TimeInForce = "PO"
	}
	if spec.trigPx > 0 {
		od.TriggerPrice = spec.trigPx
		od.Type = triggerTypes[spec.tpsl+strconv.FormatBool(spec.trigMarket)]
		if spec.tpsl == "tp" {
			od.TakeProfitPrice = spec.trigPx
		} else {
			od.StopLossPrice = spec.trigPx
		}
	}
	switch {
	case res.Resting != nil:
		od.ID = itoa(res.Resting.Oid)
	case res.Filled != nil:
		od.ID = itoa(res.Filled.Oid)
		od.Filled, od.Average = pf(res.Filled.TotalSz), pf(res.Filled.AvgPx)
		od.Remaining, od.Cost = math.Max(od.Amount-od.Filled, 0), od.Filled*od.Average
		od.LastTradeTimestamp = now
		switch {
		case od.Remaining == 0:
			od.Status = banexg.OdStatusFilled
		case spec.tif == "Ioc":
			od.Status = banexg.OdStatusCanceled // the unfilled rest of an IOC order is dropped
		default:
			od.Status = banexg.OdStatusPartFilled
		}
	default:
		// waitingForTrigger / waitingForFill style statuses carry the oid in a nested object
		od.Info = banexg.InfoOf(map[string]interface{}{"status": res})
	}
	return od
}

// CancelOrder cancels by oid, or by client order id when id is 0x + 32 hex (or params ParamClientOrderId).
func (e *Hyperliquid) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	e.HurryClock() // never wait for a clock measurement to cancel
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if id == "" {
		id = utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	}
	var action omap
	od := &banexg.Order{Symbol: market.Symbol, Status: banexg.OdStatusCanceled, Timestamp: e.MilliSeconds()}
	if validCloid(id) {
		od.ClientOrderID = id
		action = omap{{"type", "cancelByCloid"}, {"cancels", []interface{}{omap{{"asset", marketAsset(market)}, {"cloid", id}}}}}
	} else {
		oid, ok := orderRef(id).(int64)
		if !ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order id %q", id)
		}
		od.ID = id
		action = omap{{"type", "cancel"}, {"cancels", []interface{}{omap{{"a", marketAsset(market)}, {"o", oid}}}}}
	}
	rsp, err := e.postAction(action, args)
	if err != nil {
		return nil, err
	}
	if _, err = firstResult(rsp); err != nil {
		return nil, err
	}
	od.LastUpdateTimestamp = od.Timestamp
	return od, nil
}

// EditOrder modifies an order (batchModify). The existing order is read first so that time in force,
// reduce-only, trigger settings and client id are kept; a non-positive amount or price keeps the old one.
// The modified order may get a new oid.
func (e *Hyperliquid) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cur, err := e.fetchOrderRaw(orderId, args)
	if err != nil {
		return nil, err
	}
	raw, oldID := cur.Order, itoa(cur.Order.Oid)
	if side == "" {
		side = sideFromWire(raw.Side)
	}
	if amount <= 0 {
		amount = pf(raw.Sz)
	}
	if price <= 0 {
		price = pf(raw.LimitPx)
	}
	spec := &orderSpec{asset: marketAsset(market), isBuy: side == banexg.OdSideBuy, reduceOnly: raw.ReduceOnly, cloid: raw.Cloid, tif: raw.Tif}
	if amount, err = e.PrecAmount(market, amount); err != nil {
		return nil, err
	}
	spec.amt = amount
	spec.price, _ = e.PrecPrice(market, price)
	if raw.IsTrigger {
		spec.trigPx, spec.tif = pf(raw.TriggerPx), ""
		spec.tpsl = "tp"
		if strings.HasPrefix(raw.OrderType, "Stop") {
			spec.tpsl = "sl"
		}
		spec.trigMarket = strings.HasSuffix(raw.OrderType, "Market")
	} else if spec.tif == "" {
		spec.tif = "Gtc"
	}
	wire, werr := spec.wire()
	if werr != nil {
		return nil, errs.New(errs.CodeParamInvalid, werr)
	}
	action := omap{{"type", "batchModify"}, {"modifies", []interface{}{omap{{"oid", orderRef(oldID)}, {"order", wire}}}}}
	rsp, err := e.postAction(action, args)
	if err != nil {
		return nil, err
	}
	res, err := firstResult(rsp)
	if err != nil {
		return nil, err
	}
	od := e.orderFromResult(market, spec, res, e.MilliSeconds())
	if od.ID == "" {
		od.ID = oldID
	}
	od.Type = orderTypeMap[raw.OrderType]
	return od, nil
}

// SetLeverage sets the leverage of a perp symbol (updateLeverage). Cross margin is used unless
// banexg.ParamMarginMode is isolated or SetMarginMode chose isolated for the symbol.
func (e *Hyperliquid) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage < 1 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage %v", leverage)
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "leverage applies to perpetual contracts only")
	}
	mode := utils.PopMapVal(args, banexg.ParamMarginMode, e.defaultMarginMode(args, market.Symbol))
	mode, err = banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	lev := int(math.Round(leverage))
	action := omap{{"type", "updateLeverage"}, {"asset", marketAsset(market)}, {"isCross", mode == banexg.MarginCross}, {"leverage", lev}}
	if _, err := e.postAction(action, args); err != nil {
		return nil, err
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, float64(lev))
	return map[string]interface{}{"symbol": market.Symbol, "leverage": lev, "marginMode": mode}, nil
}

// SetMarginMode switches cross/isolated of a perp symbol. Hyperliquid sets the mode together with the
// leverage, so the leverage comes from params[banexg.ParamLeverage], else the last known one for the symbol.
// The exchange refuses the change while a position is open.
func (e *Hyperliquid) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, banexg.ErrMarginModeUnsupported(e.Name, "perpetual contracts only")
	}
	lev := utils.PopMapVal(args, banexg.ParamLeverage, 0.0)
	if lev <= 0 {
		lev, _ = e.GetLeverage(market.Symbol, 0, e.GetAccName(args))
	}
	if lev <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "Hyperliquid sets margin mode with leverage: pass params[%q]", banexg.ParamLeverage)
	}
	args[banexg.ParamMarginMode] = mode
	res, err := e.SetLeverage(lev, market.Symbol, args)
	if err != nil {
		return nil, err
	}
	e.marginModeLock.Lock()
	if e.marginModes == nil {
		e.marginModes = make(map[string]string)
	}
	e.marginModes[e.GetAccName(args)+"|"+market.Symbol] = mode
	e.marginModeLock.Unlock()
	return res, nil
}

func (e *Hyperliquid) defaultMarginMode(args map[string]interface{}, symbol string) string {
	e.marginModeLock.Lock()
	defer e.marginModeLock.Unlock()
	if mode, ok := e.marginModes[e.GetAccName(args)+"|"+symbol]; ok {
		return mode
	}
	return banexg.MarginCross
}

// BuildClientOrderID builds a 128 bit cloid: {hash(namespace) 8 hex}{orderID 16 hex}{random 8 hex}.
func (*Hyperliquid) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	var suffix uint32
	if randomize {
		suffix = rand.Uint32()
	}
	return fmt.Sprintf("0x%08x%016x%08x", banexg.NamespaceHash32(namespace), orderID, suffix)
}

// ParseClientOrderID returns the orderID encoded by BuildClientOrderID, or 0 when the namespace differs.
func (*Hyperliquid) ParseClientOrderID(botName, clientID string) int64 {
	var ns uint32
	var id int64
	if !validCloid(clientID) {
		return 0
	}
	if _, err := fmt.Sscanf(clientID[2:10], "%x", &ns); err != nil || ns != banexg.NamespaceHash32(botName) {
		return 0
	}
	if _, err := fmt.Sscanf(clientID[10:26], "%x", &id); err != nil || id < 0 {
		return 0
	}
	return id
}

var _ banexg.OrderEventCapability = (*Hyperliquid)(nil)
var _ banexg.ClientOrderCapability = (*Hyperliquid)(nil)
var _ banexg.MarginModeSetter = (*Hyperliquid)(nil)
