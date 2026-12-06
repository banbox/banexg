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
	case postOnly || odType == banexg.OdTypeLimitMaker || tif == banexg.TimeInForcePO || tif == banexg.TimeInForceGTX:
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

// hedgeSides reads positionSide: long/short means hedge mode, anything else one-way mode.
func hedgeSides(args map[string]interface{}) (posSide string, hedge bool) {
	posSide = strings.ToLower(utils.PopMapVal(args, banexg.ParamPositionSide, ""))
	return posSide, posSide == banexg.PosSideLong || posSide == banexg.PosSideShort
}

// setContractArgs fills the symbol/productType/margin fields shared by all mix order requests.
func (e *Bitget) setContractArgs(args map[string]interface{}, market *banexg.Market) {
	args["symbol"] = market.ID
	args["productType"] = productTypeOf(market)
	args["marginCoin"] = market.SettleID
}

func (e *Bitget) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	trigger := utils.PopMapVal(args, banexg.ParamTriggerPrice, float64(0))
	stopLoss := utils.PopMapVal(args, banexg.ParamStopLossPrice, float64(0))
	takeProfit := utils.PopMapVal(args, banexg.ParamTakeProfitPrice, float64(0))
	closeAll := utils.PopMapVal(args, banexg.ParamClosePosition, false)
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false) || trigger != 0 || stopLoss != 0 || takeProfit != 0
	postOnly := utils.PopMapVal(args, banexg.ParamPostOnly, false)
	tif := utils.PopMapVal(args, banexg.ParamTimeInForce, "")
	reduceOnly := utils.PopMapVal(args, banexg.ParamReduceOnly, false)
	cost := utils.PopMapVal(args, banexg.ParamCost, 0.0)
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, e.defaultMarginMode(args, market.Symbol))
	posSide, hedge := hedgeSides(args)
	side = strings.ToLower(side)
	ordType := "limit"
	if odType == banexg.OdTypeMarket {
		ordType = "market"
	}
	if clientOid := utils.PopMapVal(args, banexg.ParamClientOrderId, ""); clientOid != "" {
		args["clientOid"] = clientOid
	}
	args["side"] = side
	args["orderType"] = ordType
	if force := forceOf(odType, tif, postOnly); force != "" && !algo {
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
		args["size"] = fmtFloat(precCost)
	} else if !closeAll || !market.Contract {
		precAmt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["size"] = fmtFloat(precAmt)
	}
	if price > 0 && ordType == "limit" {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = fmtFloat(precPrice)
	}
	method := MethodSpotPostPlaceOrder
	var planType string
	if market.Spot {
		args["symbol"] = market.ID
		if algo {
			method = MethodSpotPostPlanOrder
			setSpotPlanArgs(args, ordType, spotBuyQuote, firstNonZero(trigger, stopLoss, takeProfit))
		}
	} else {
		e.setContractArgs(args, market)
		method = MethodMixPostPlaceOrder
		if !algo {
			args["marginMode"] = bitgetMarginMode(marginMode)
		}
		if hedge {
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
			if stopLoss != 0 && takeProfit != 0 {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "pass only one of stopLossPrice/takeProfitPrice per order")
			}
			method = MethodMixPostTpslOrder
			planType = setTpslArgs(args, side, posSide, hedge, closeAll, stopLoss, takeProfit)
		} else if trigger != 0 {
			method = MethodMixPostPlanOrder
			planType = PlanNormal
			args["planType"] = PlanNormal
			args["marginMode"] = bitgetMarginMode(marginMode)
			args["triggerPrice"] = fmtFloat(trigger)
			setDefault(args, "triggerType", "mark_price")
			delete(args, "force")
		}
	}
	res, err := request[OrderResult](e, method, args)
	if err != nil {
		return nil, err
	}
	order := &banexg.Order{
		ID: res.OrderId, ClientOrderID: res.ClientOid, Symbol: symbol, Type: odType, Side: side,
		Amount: amount, Price: price, Status: banexg.OdStatusOpen, PositionSide: posSide,
		ReduceOnly: reduceOnly, PostOnly: forceOf(odType, tif, postOnly) == "post_only",
		TriggerPrice: trigger, StopLossPrice: stopLoss, TakeProfitPrice: takeProfit,
	}
	if algo {
		order.ID = AlgoIDPrefix + res.OrderId
		order.Info = map[string]interface{}{"planType": planType}
	}
	return order, nil
}

func firstNonZero(vals ...float64) float64 {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}

// setSpotPlanArgs converts args of a spot order into a place-plan-order request.
func setSpotPlanArgs(args map[string]interface{}, ordType string, quoteSize bool, trigger float64) {
	args["triggerPrice"] = fmtFloat(trigger)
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
	args["triggerPrice"] = fmtFloat(trigger)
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
		args[sizeKey] = fmtFloat(precAmt)
	}
	if price > 0 {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args[priceKey] = fmtFloat(precPrice)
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
