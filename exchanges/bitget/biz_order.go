package bitget

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// bitgetMarginMode converts a banexg margin mode to the Bitget wording.
func bitgetMarginMode(mode string) string {
	if mode == banexg.MarginIsolated {
		return "isolated"
	}
	return "crossed"
}

// forceOf returns the Bitget "force" (time in force) of an order; "" for market orders.
func forceOf(odType, tif string, postOnly bool) string {
	if odType == banexg.OdTypeMarket {
		return ""
	}
	switch {
	case postOnly:
		return "post_only"
	case tif == banexg.TimeInForceIOC:
		return "ioc"
	case tif == banexg.TimeInForceFOK:
		return "fok"
	}
	return "gtc"
}

func setOrderID(args map[string]interface{}, orderId string) *errs.Error {
	clientOid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if orderId != "" {
		args["orderId"] = orderId
		return nil
	}
	if clientOid != "" {
		args["clientOid"] = clientOid
		return nil
	}
	return errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
}

func setDefault(args map[string]interface{}, key string, val interface{}) {
	if _, ok := args[key]; !ok {
		args[key] = val
	}
}

// setContractArgs fills the symbol/productType/margin fields shared by all mix order requests.
func (e *Bitget) setContractArgs(args map[string]interface{}, market *banexg.Market) {
	args["symbol"] = market.ID
	args["productType"] = productTypeOf(market)
	args["marginCoin"] = market.SettleID
}

// Standard CreateOrder options: spot has no position, contracts are sized by amount only.
const (
	spotOrderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdTrigger | banexg.OrdSLTP | banexg.OrdCost
	mixOrderOpts  = banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdTrigger | banexg.OrdSLTP |
		banexg.OrdReduceOnly | banexg.OrdPosSide | banexg.OrdClosePosition
)

var (
	// nativeOrderTypes are the supported order types and their Bitget orderType
	nativeOrderTypes = map[string]string{
		banexg.OdTypeMarket: "market", banexg.OdTypeStopMarket: "market", banexg.OdTypeTakeProfitMarket: "market",
		banexg.OdTypeLimit: "limit", banexg.OdTypeStopLimit: "limit", banexg.OdTypeTakeProfitLimit: "limit",
	}
	triggerTypes = map[string]string{banexg.TriggerByLast: "fill_price", banexg.TriggerByMark: "mark_price"}
)

func (e *Bitget) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	ordType, ok := nativeOrderTypes[odType]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "bitget does not support order type %s", odType)
	}
	triggerType, err := banexg.PopTriggerBy(args, triggerTypes)
	if err != nil {
		return nil, err
	}
	supported := banexg.OrderOpt(mixOrderOpts)
	if market.Spot {
		supported = spotOrderOpts
	}
	o, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	closeAll, reduceOnly, cost, tif := o.ClosePosition, o.ReduceOnly, o.Cost, o.TimeInForce
	price1, isTP, err := o.OneTrigger(odType)
	if err != nil {
		return nil, err
	}
	// triggerPrice of a take_profit_* type is a take profit; of the others a plain price trigger
	var trigger, stopLoss, takeProfit float64
	switch {
	case isTP:
		takeProfit = price1
	case o.TriggerPrice != 0:
		trigger = price1
	default:
		stopLoss = price1
	}
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	hasTrigger := price1 != 0
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false) || hasTrigger
	switch tif {
	case "", banexg.TimeInForceGTC, banexg.TimeInForceIOC, banexg.TimeInForceFOK:
	default:
		return nil, errs.NewMsg(banexg.TifCode(tif), "bitget does not support timeInForce %s", tif)
	}
	postOnly := o.PostOnly
	if postOnly && ordType == "market" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly only applies to resting limit orders")
	}
	if algo && (postOnly || tif == banexg.TimeInForceIOC || tif == banexg.TimeInForceFOK) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "bitget plan orders do not support postOnly or timeInForce")
	}
	if triggerType != "" {
		if !algo {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "triggerBy only applies to trigger orders")
		}
		args["triggerType"] = triggerType
	}
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, e.defaultMarginMode(args, market.Symbol))
	posSide := o.PositionSide
	hedge := posSide == banexg.PosSideLong || posSide == banexg.PosSideShort
	side = strings.ToLower(side)
	if o.ClientOrderID != "" {
		args["clientOid"] = o.ClientOrderID
	}
	args["side"] = side
	args["orderType"] = ordType
	force := forceOf(ordType, tif, postOnly)
	if force != "" && !algo {
		args["force"] = force
	}
	spotBuyQuote := market.Spot && ordType == "market" && side == banexg.OdSideBuy
	if spotBuyQuote { // spot market buy is sized in quote currency
		if cost <= 0 {
			cost = amount * price
		}
		if cost <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "spot market buy needs params cost (quote amount) or a reference price")
		}
		precCost, err := e.PrecCost(market, cost)
		if err != nil {
			return nil, err
		}
		args["size"] = utils.FmtFloat(precCost)
	} else if !closeAll || !market.Contract {
		precAmt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["size"] = utils.FmtFloat(precAmt)
	}
	if price > 0 && ordType == "limit" {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = utils.FmtFloat(precPrice)
	}
	method := MethodSpotPostPlaceOrder
	var planType string
	if market.Spot {
		args["symbol"] = market.ID
		if algo {
			method = MethodSpotPostPlanOrder
			setSpotPlanArgs(args, ordType, spotBuyQuote, price1)
		}
	} else {
		e.setContractArgs(args, market)
		method = MethodMixPostPlaceOrder
		if !algo {
			args["marginMode"] = bitgetMarginMode(marginMode)
		}
		if hedge {
			if err := banexg.CheckReduceSide(side, o); err != nil {
				return nil, err
			}
			// hedge mode: Bitget's side is the position direction (close long = buy+close), not the trade direction
			args["tradeSide"] = "close"
			if (posSide == banexg.PosSideLong) == (side == banexg.OdSideBuy) {
				args["tradeSide"] = "open"
			}
			args["side"] = banexg.OdSideSell
			if posSide == banexg.PosSideLong {
				args["side"] = banexg.OdSideBuy
			}
		} else if reduceOnly {
			args["reduceOnly"] = "YES"
		}
		if stopLoss != 0 || takeProfit != 0 {
			method = MethodMixPostTpslOrder
			planType = setTpslArgs(args, side, posSide, hedge, closeAll, stopLoss, takeProfit)
		} else if trigger != 0 {
			method = MethodMixPostPlanOrder
			planType = PlanNormal
			args["planType"] = PlanNormal
			args["marginMode"] = bitgetMarginMode(marginMode)
			args["triggerPrice"] = utils.FmtFloat(trigger)
			setDefault(args, "triggerType", "mark_price")
			delete(args, "force")
		}
	}
	send.Mark(o.ClientOrderID)
	res, err := request[OrderResult](e, method, args)
	if err != nil {
		return nil, err
	}
	order := &banexg.Order{
		ID: res.OrderId, ClientOrderID: res.ClientOid, Symbol: symbol, Type: odType, Side: side,
		Amount: amount, Price: price, Status: banexg.OdStatusOpen, PositionSide: posSide,
		ReduceOnly: reduceOnly, PostOnly: postOnly,
		TriggerPrice: trigger, StopLossPrice: stopLoss, TakeProfitPrice: takeProfit,
	}
	if algo {
		order.ID = AlgoIDPrefix + res.OrderId
		order.Info = banexg.InfoOf(map[string]interface{}{"planType": planType})
	}
	return order, nil
}

// setSpotPlanArgs converts args of a spot order into a place-plan-order request.
func setSpotPlanArgs(args map[string]interface{}, ordType string, quoteSize bool, trigger float64) {
	args["triggerPrice"] = utils.FmtFloat(trigger)
	setDefault(args, "triggerType", "mark_price")
	args["planType"] = "amount"
	if quoteSize {
		args["planType"] = "total"
	}
	if p, ok := args["price"]; ok {
		args["executePrice"] = p
		delete(args, "price")
	}
}

// setTpslArgs prepares a place-tpsl-order request and returns its planType.
// holdSide is the position direction: long/short in hedge mode, buy/sell in one-way mode.
func setTpslArgs(args map[string]interface{}, side, posSide string, hedge, closeAll bool, stopLoss, takeProfit float64) string {
	planType, trigger := PlanLoss, stopLoss
	if takeProfit != 0 {
		planType, trigger = PlanProfit, takeProfit
	}
	if closeAll {
		planType = map[string]string{PlanLoss: "pos_loss", PlanProfit: "pos_profit"}[planType]
		delete(args, "size")
	}
	args["planType"] = planType
	args["triggerPrice"] = utils.FmtFloat(trigger)
	setDefault(args, "triggerType", "mark_price")
	if p, ok := args["price"]; ok {
		args["executePrice"] = p
		delete(args, "price")
	}
	if hedge {
		args["holdSide"] = posSide
	} else if side == banexg.OdSideSell {
		args["holdSide"] = "buy"
	} else {
		args["holdSide"] = "sell"
	}
	for _, key := range []string{"side", "orderType", "force", "marginMode", "tradeSide", "reduceOnly"} {
		delete(args, key)
	}
	return planType
}

func (e *Bitget) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(orderId, AlgoIDPrefix) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "bitget EditOrder does not support plan orders, cancel and recreate")
	}
	if err := setOrderID(args, orderId); err != nil {
		return nil, err
	}
	// only amount and price change; positionSide is accepted and ignored
	if _, err = e.ParseOrderOpts(args, market, banexg.OrdPosSide); err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	method, sizeKey, priceKey := MethodSpotPostCancelReplace, "size", "price"
	if market.Contract {
		method, sizeKey, priceKey = MethodMixPostModifyOrder, "newSize", "newPrice"
		args["productType"] = productTypeOf(market)
		setDefault(args, "newClientOid", "e"+utils.UUID(24)) // required by modify-order
	}
	if amount > 0 {
		precAmt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args[sizeKey] = utils.FmtFloat(precAmt)
	}
	if price > 0 {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args[priceKey] = utils.FmtFloat(precPrice)
	}
	res, err := request[OrderResult](e, method, args)
	if err != nil {
		return nil, err
	}
	if res.Success == "failure" {
		return nil, newBitgetError("", res.Msg)
	}
	return &banexg.Order{
		ID: res.OrderId, ClientOrderID: res.ClientOid, Symbol: symbol, Side: side,
		Amount: amount, Price: price, Status: banexg.OdStatusOpen,
	}, nil
}

func (e *Bitget) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if strings.HasPrefix(id, AlgoIDPrefix) {
		algo, id = true, strings.TrimPrefix(id, AlgoIDPrefix)
	}
	if err := setOrderID(args, id); err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	var res OrderResult
	switch {
	case algo && market.Contract:
		res, err = e.cancelMixPlanOrder(market, args)
	case algo:
		res, err = request[OrderResult](e, MethodSpotPostCancelPlan, args)
	case market.Contract:
		e.setContractArgs(args, market)
		res, err = request[OrderResult](e, MethodMixPostCancelOrder, args)
	default:
		res, err = request[OrderResult](e, MethodSpotPostCancelOrder, args)
	}
	if err != nil {
		return nil, err
	}
	order := &banexg.Order{ID: res.OrderId, ClientOrderID: res.ClientOid, Symbol: symbol, Status: banexg.OdStatusCanceled}
	if order.ID == "" {
		order.ID = id
	}
	if algo {
		order.ID = AlgoIDPrefix + order.ID
	}
	return order, nil
}

// cancelMixPlanOrder cancels a plan order; unless planType is given every plan type is tried.
func (e *Bitget) cancelMixPlanOrder(market *banexg.Market, args map[string]interface{}) (OrderResult, *errs.Error) {
	e.setContractArgs(args, market)
	item := map[string]interface{}{}
	for _, key := range []string{"orderId", "clientOid"} {
		if val, ok := args[key]; ok {
			item[key] = val
			delete(args, key)
		}
	}
	args["orderIdList"] = []map[string]interface{}{item}
	planTypes := []string{PlanNormal, PlanProfitLoss, PlanTrack}
	if pt := utils.GetMapVal(args, "planType", ""); pt != "" {
		planTypes = []string{pt}
	}
	var lastErr *errs.Error
	for _, pt := range planTypes {
		query := utils.SafeParams(args)
		query["planType"] = pt
		data, err := request[map[string]interface{}](e, MethodMixPostCancelPlan, query)
		if err == nil {
			// success/failure lists: a failure entry carries the reason
			if failed := itemMaps(data["failureList"]); len(failed) > 0 {
				lastErr = newBitgetError(getString(failed[0], "errorCode"), getString(failed[0], "errorMsg"))
				continue
			}
			return OrderResult{OrderId: getString(item, "orderId"), ClientOid: getString(item, "clientOid")}, nil
		}
		lastErr = err
	}
	return OrderResult{}, lastErr
}
