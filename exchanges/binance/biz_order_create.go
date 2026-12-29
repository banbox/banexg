package binance

import (
	"context"
	"maps"
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

func isBnbOrderType(market *banexg.Market, odType string) bool {
	var allows []string
	allows = utils.GetMapVal(market.Info.Map(), "orderTypes", allows)
	return utils.ArrContains(allows, odType)
}

// binance order type names (the lower-cased wire values) that differ from banexg's
const (
	bnStop          = "stop"            // futures stop limit
	bnStopLoss      = "stop_loss"       // spot stop market
	bnStopLossLimit = "stop_loss_limit" // spot stop limit
	bnTakeProfit    = "take_profit"     // futures take profit limit, spot take profit market
	bnLimitMaker    = "limit_maker"     // spot post only
)

// futuresNames reports whether a market names trigger orders the futures way; spot markets of
// binance-compatible venues (aster) may do so too.
func futuresNames(market *banexg.Market) bool {
	return market.Contract || isBnbOrderType(market, "STOP_MARKET")
}

// optionOrderArgs adapts CreateOrder args to POST /eapi/v1/order, which names the client id clientOrderId and has no
// position side, trigger or margin fields. Anything it cannot express is refused rather than dropped.
// https://developers.binance.com/en/docs/catalog/core-trading-derivatives-trading-options/api/rest-api/trade#new-order
func optionOrderArgs(args map[string]interface{}, sor bool, marginMode string) *errs.Error {
	if sor || marginMode != "" {
		return errs.NewMsg(errs.CodeNotSupport, "binance option orders take no %s or %s", ParamSor, banexg.ParamMarginMode)
	}
	if side, ok := args["positionSide"]; ok {
		if side != "BOTH" {
			return errs.NewMsg(errs.CodeNotSupport, "binance option orders have no %s", banexg.ParamPositionSide)
		}
		delete(args, "positionSide")
	}
	for _, key := range []string{"workingType", "callbackRate", "goodTillDate", "activationPrice", banexg.ParamClosePosition} {
		if _, ok := args[key]; ok {
			return errs.NewMsg(errs.CodeNotSupport, "binance option orders do not support %s", key)
		}
	}
	args["clientOrderId"] = args["newClientOrderId"]
	delete(args, "newClientOrderId")
	return nil
}

// bnOrderType translates a banexg order type into the binance name for the market.
func bnOrderType(market *banexg.Market, odType string) string {
	if futuresNames(market) {
		switch odType {
		case banexg.OdTypeStopLimit:
			return bnStop
		case banexg.OdTypeTakeProfitLimit:
			return bnTakeProfit
		}
		return odType
	}
	switch odType {
	case banexg.OdTypeStopMarket:
		return bnStopLoss
	case banexg.OdTypeStopLimit:
		return bnStopLossLimit
	case banexg.OdTypeTakeProfitMarket:
		return bnTakeProfit
	}
	return odType
}

// stdOrderType translates a binance order type back; TAKE_PROFIT has a price only as a futures limit order.
func stdOrderType(native string, price float64) string {
	switch native = strings.ToLower(native); native {
	case bnStop, bnStopLossLimit:
		return banexg.OdTypeStopLimit
	case bnStopLoss:
		return banexg.OdTypeStopMarket
	case bnTakeProfit:
		if price > 0 {
			return banexg.OdTypeTakeProfitLimit
		}
		return banexg.OdTypeTakeProfitMarket
	case bnLimitMaker:
		return banexg.OdTypeLimit
	}
	return native
}

/*
CreateOrder 提交订单到交易所

:see: https://binance-docs.github.io/apidocs/spot/en/#new-order-trade

	:see: https://binance-docs.github.io/apidocs/spot/en/#test-new-order-trade
	:see: https://binance-docs.github.io/apidocs/futures/en/#new-order-trade
	:see: https://binance-docs.github.io/apidocs/delivery/en/#new-order-trade
	:see: https://binance-docs.github.io/apidocs/voptions/en/#new-order-trade
	:see: https://binance-docs.github.io/apidocs/spot/en/#new-order-using-sor-trade
	:see: https://binance-docs.github.io/apidocs/spot/en/#test-new-order-using-sor-trade
	:param str symbol: unified symbol of the market to create an order in
	:param str type: 'MARKET' or 'LIMIT' or 'STOP_LOSS' or 'STOP_LOSS_LIMIT' or 'TAKE_PROFIT' or 'TAKE_PROFIT_LIMIT' or 'STOP'
	:param str side: 'buy' or 'sell'
	:param float amount: how much of currency you want to trade in units of base currency
	:param float [price]: the price at which the order is to be fullfilled, in units of the quote currency, ignored in market orders
	:param dict [params]: extra parameters specific to the exchange API endpoint
	:param str [params.marginMode]: 'cross' or 'isolated', for spot margin trading
	:param boolean [params.sor]: *spot only* whether to use SOR(Smart Order Routing) or not, default is False
	:param boolean [params.test]: *spot only* whether to use the test endpoint or not, default is False
	:returns dict: an `order structure <https://docs.ccxt.com/#/?id=order-structure>`
*/
func (e *Binance) CreateOrder(symbol, odType, side string, amount float64, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	reqType := odType
	odType = bnOrderType(market, odType)
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	sor := utils.PopMapVal(args, ParamSor, false)
	delete(args, banexg.ParamBrokerId) // read from params below, not a wire field
	workingType, err := banexg.PopTriggerBy(args, workingTypes)
	if err != nil {
		return nil, err
	}
	o, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdCost|banexg.OrdPosSide|banexg.OrdTrailing|banexg.OrdSTP|
		banexg.OrdGTD|banexg.OrdClosePosition)
	if err != nil {
		return nil, err
	}
	// trailingDelta is native on spot/margin trigger orders only
	if market.Contract || reqType == banexg.OdTypeMarket || reqType == banexg.OdTypeLimit {
		if err = banexg.RejectRenamed(args, "trailingDelta", banexg.ParamCallbackRate); err != nil {
			return nil, err
		}
	}
	sl, tp, err := o.TypeTriggers(reqType)
	if err != nil {
		return nil, err
	}
	if sl != 0 && tp != 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "binance takes one trigger per order; create two orders")
	}
	if reqType == banexg.OdTypeTrailingStopMarket && sl+tp != 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s orders activate by %s", reqType, banexg.ParamActivationPrice)
	}
	if market.Contract {
		if err = banexg.CheckReduceSide(strings.ToLower(side), o); err != nil {
			return nil, err
		}
	}
	if o.TrailingDistance != 0 || o.TrailingStep != 0 || o.Trailing {
		return nil, errs.NewMsg(errs.CodeNotSupport, "binance trails by %s only", banexg.ParamCallbackRate)
	}
	// options that binance names the same (or nearly) go back on the wire
	if workingType != "" {
		args["workingType"] = workingType
	}
	if o.TimeInForce != "" {
		args["timeInForce"] = o.TimeInForce
	}
	if o.PositionSide != "" && (market.Contract || o.PositionSide != banexg.PosSideBoth) {
		args["positionSide"] = strings.ToUpper(o.PositionSide)
	}
	if o.ReduceOnly {
		args[banexg.ParamReduceOnly] = true
	}
	if o.ClosePosition {
		args[banexg.ParamClosePosition] = true
	}
	if o.GoodTillDate > 0 {
		args["goodTillDate"] = o.GoodTillDate
	}
	if o.ActivationPrice > 0 {
		args["activationPrice"] = o.ActivationPrice
	}
	if o.SelfTradePrevention != "" {
		args["selfTradePreventionMode"] = o.SelfTradePrevention
	}
	postOnly, timeInForce := o.PostOnly, o.TimeInForce
	if postOnly {
		if banexg.IsMarketOrder(reqType) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		// 币安仅现货支持limit_maker，合约用GTX
		if market.Spot || market.Type == banexg.MarketMargin {
			if reqType != banexg.OdTypeLimit || sl+tp != 0 || o.CallbackRate != 0 {
				return nil, errs.NewMsg(errs.CodeNotSupport, "binance spot has no post only trigger orders")
			}
			odType = bnLimitMaker
		} else {
			timeInForce = banexg.TimeInForceGTX
			if market.Option {
				args["postOnly"] = true // options also document this flag
			}
		}
	}
	isMarket := odType == banexg.OdTypeMarket
	isLimit := odType == banexg.OdTypeLimit
	stopLossPrice, takeProfitPrice := sl, tp
	// spot and margin trail by trailingDelta, in basis points
	trailingDelta := 0
	if o.CallbackRate > 0 {
		if market.Contract {
			args["callbackRate"] = o.CallbackRate
		} else {
			trailingDelta = int(math.Round(o.CallbackRate * 100))
			args["trailingDelta"] = trailingDelta
		}
	}
	isStopLoss := stopLossPrice != float64(0) || trailingDelta != 0
	isTakeProfit := takeProfitPrice != float64(0)
	args["symbol"] = market.ID
	args["side"] = strings.ToUpper(side)
	if market.Type == banexg.MarketMargin || marginMode != "" {
		reduceOnly := utils.PopMapVal(args, banexg.ParamReduceOnly, false)
		if reduceOnly {
			args["sideEffectType"] = "AUTO_REPAY"
		}
	}
	stopPrice := float64(0)
	if isStopLoss {
		stopPrice = stopLossPrice
		if isMarket {
			odType = bnStopLoss
			if market.Contract {
				odType = banexg.OdTypeStopMarket
			}
		} else if isLimit {
			odType = bnStopLossLimit
			if market.Contract {
				odType = bnStop
			}
		}
	} else if isTakeProfit {
		stopPrice = takeProfitPrice
		if isMarket {
			odType = bnTakeProfit
			if market.Contract {
				odType = banexg.OdTypeTakeProfitMarket
			}
		} else if isLimit {
			odType = banexg.OdTypeTakeProfitLimit
			if market.Contract {
				odType = bnTakeProfit
			}
		}
	}
	if marginMode == banexg.MarginIsolated {
		args["isIsolated"] = true
	}
	clientOrderId := o.ClientOrderID
	if clientOrderId == "" {
		brokerId := utils.GetMapVal(params, banexg.ParamBrokerId, "")
		clientOrderId = brokerId + utils.UUID(22)
	}
	args["newClientOrderId"] = clientOrderId // optionOrderArgs renames it for the options API
	odRspType := "RESULT"
	if market.Spot || market.Type == banexg.MarketMargin {
		if rspType, ok := e.newOrderRespType[odType]; ok {
			odRspType = rspType
		}
	}
	// 'ACK' for order id, 'RESULT' for full order or 'FULL' for order with fills
	args["newOrderRespType"] = odRspType
	exgOdType := strings.ToUpper(odType)
	if o.Cost > 0 && !(market.Spot && odType == banexg.OdTypeMarket) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "%s applies to spot market orders only", banexg.ParamCost)
	}
	if market.Option && odType != banexg.OdTypeLimit || !market.Option && !isBnbOrderType(market, exgOdType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "invalid order type %s for %s market", exgOdType, market.Type)
	}
	args["type"] = exgOdType
	timeInForceRequired, priceRequired, stopPriceRequired, quantityRequired := false, false, false, false
	/*
	   # spot/margin
	   #
	   #     LIMIT                timeInForce, quantity, price
	   #     MARKET               quantity or quoteOrderQty
	   #     STOP_LOSS            quantity, stopPrice
	   #     STOP_LOSS_LIMIT      timeInForce, quantity, price, stopPrice
	   #     TAKE_PROFIT          quantity, stopPrice
	   #     TAKE_PROFIT_LIMIT    timeInForce, quantity, price, stopPrice
	   #     LIMIT_MAKER          quantity, price
	   #
	   # futures
	   #
	   #     LIMIT                timeInForce, quantity, price
	   #     MARKET               quantity
	   #     STOP/TAKE_PROFIT     quantity, price, stopPrice
	   #     STOP_MARKET          stopPrice
	   #     TAKE_PROFIT_MARKET   stopPrice
	   #     TRAILING_STOP_MARKET callbackRate
	*/
	if odType == banexg.OdTypeMarket {
		quantityRequired = true
		if market.Spot {
			cost := o.Cost
			if cost == 0 && price != 0 {
				cost = amount * price
			}
			if cost != 0 {
				precRes, err := e.PrecCost(market, cost)
				if err != nil {
					return nil, err
				}
				args["quoteOrderQty"] = precRes
				quantityRequired = false
			}
		}
	} else if odType == banexg.OdTypeLimit {
		priceRequired = true
		timeInForceRequired = true
		quantityRequired = true
	} else if odType == bnStopLoss || odType == bnTakeProfit {
		stopPriceRequired = true
		quantityRequired = true
		if odType == bnTakeProfit && futuresNames(market) {
			priceRequired = true
		}
	} else if odType == bnStopLossLimit || odType == banexg.OdTypeTakeProfitLimit {
		quantityRequired = true
		stopPriceRequired = true
		priceRequired = true
		timeInForceRequired = true
	} else if odType == bnLimitMaker {
		priceRequired = true
		quantityRequired = true
	} else if odType == bnStop {
		quantityRequired = true
		stopPriceRequired = true
		priceRequired = true
	} else if odType == banexg.OdTypeStopMarket || odType == banexg.OdTypeTakeProfitMarket {
		closePosition := utils.GetMapVal(args, banexg.ParamClosePosition, false)
		if !closePosition {
			quantityRequired = true
		}
		stopPriceRequired = true
	} else if odType == banexg.OdTypeTrailingStopMarket {
		quantityRequired = true
		if o.CallbackRate == 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "createOrder require callbackRate for %s order", odType)
		}
	}
	if quantityRequired {
		amtStr, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["quantity"] = optDiv(amtStr, optUnit(market))
	}
	if priceRequired {
		if price == 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "createOrder require price for %s order", odType)
		}
		priceStr, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = optQty(priceStr, optUnit(market)) // the venue premium is per contract
	}
	// futures stop / take profit limit orders take GTX too
	if postOnly && market.Contract && (odType == bnStop || odType == bnTakeProfit) {
		args["timeInForce"] = timeInForce
	}
	if timeInForceRequired {
		if timeInForce == "" {
			timeInForce = e.TimeInForce
		}
		args["timeInForce"] = timeInForce
	}
	if stopPriceRequired {
		if market.Contract {
			if stopPrice == 0 {
				return nil, errs.NewMsg(errs.CodeParamRequired, "createOrder require stopPrice for %s order", odType)
			}
		} else if trailingDelta == 0 && stopPrice == 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "createOrder require stopPrice/callbackRate for %s order", odType)
		}
		if stopPrice != 0 {
			stopPriceStr, err := e.PrecPrice(market, stopPrice)
			if err != nil {
				return nil, err
			}
			args["stopPrice"] = stopPriceStr
		}
	}
	if timeInForce == banexg.TimeInForcePO {
		delete(args, banexg.ParamTimeInForce)
	}
	if market.Contract {
		// hedge mode (positionSide LONG/SHORT) rejects reduceOnly
		if ps := strings.ToUpper(utils.GetMapVal(args, "positionSide", "")); ps == "LONG" || ps == "SHORT" {
			delete(args, banexg.ParamReduceOnly)
		}
	}
	if market.Option {
		if err = optionOrderArgs(args, sor, marginMode); err != nil {
			return nil, err
		}
	}
	method := MethodPrivatePostOrder
	if market.Option { // option markets are Linear too: decide them first
		method = MethodEapiPrivatePostOrder
	} else if sor {
		method = MethodPrivatePostSorOrder
	} else if market.Linear {
		method = MethodFapiPrivatePostOrder
	} else if market.Inverse {
		method = MethodDapiPrivatePostOrder
	} else if market.Type == banexg.MarketMargin || marginMode != "" {
		method = MethodSapiPostMarginOrder
	}
	test := false
	if market.Spot || market.Type == banexg.MarketMargin {
		if test = utils.PopMapVal(args, ParamTest, false); test {
			method += "Test"
		}
	}
	tryNum := utils.PopMapVal(args, banexg.ParamRetry, -1)
	if tryNum < 0 {
		tryNum = e.GetRetryNum("CreateOrder", 0)
	}

	isStop := odType == bnStop || odType == banexg.OdTypeStopMarket ||
		odType == bnTakeProfit || odType == banexg.OdTypeTakeProfitMarket ||
		odType == banexg.OdTypeTrailingStopMarket
	if market.Linear && !market.Option && isStop && !e.NoAlgoOrder {
		send.Mark(clientOrderId)
		return e.createAlgoOrder(market, args, tryNum)
	}
	algoArgs := maps.Clone(args)

	send.Mark(clientOrderId)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		// COIN-M still accepts stop orders here until Binance enforces -4120 (date not announced),
		// after which they must go through the algo endpoint like USD-M
		if market.Inverse && isStop && strings.Contains(rsp.Error.Error(), "Algo Order API") {
			return e.createAlgoOrder(market, algoArgs, tryNum)
		}
		return nil, rsp.Error
	}
	if test {
		// validation only: nothing is placed, so the answer names no order
		return &banexg.Order{ClientOrderID: clientOrderId, Symbol: market.Symbol, Type: odType, Side: side, Amount: amount, Price: price}, nil
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	if method == MethodFapiPrivatePostOrder {
		od, err := parseOrder[*FutureOrder](mapSymbol, rsp)
		return e.withFillPrice(market, od, params), err
	} else if method == MethodDapiPrivatePostOrder {
		od, err := e.parseInverseOrder(mapSymbol, rsp)
		return e.withFillPrice(market, od, params), err
	} else if method == MethodEapiPrivatePostOrder {
		return e.parseOptionOrder(mapSymbol, rsp)
	} else {
		// spot margin sor
		return parseOrder[*SpotOrder](mapSymbol, rsp)
	}
}

// withFillPrice returns a filled contract order with its average price and cost. The venue's new/modify/cancel
// responses may carry executedQty but neither avgPrice nor cumQuote, even with newOrderRespType=RESULT, so the order
// is queried once. The order already stands: a failed or older query leaves the response as it is (Average and Cost
// 0), and the caller can FetchOrder it again.
func (e *Binance) withFillPrice(market *banexg.Market, od *banexg.Order, params map[string]interface{}) *banexg.Order {
	if od == nil || od.Filled <= 0 || od.Average > 0 || od.ID == "" {
		return od
	}
	query := map[string]interface{}{}
	for _, key := range []string{banexg.ParamAccount, banexg.ParamContext} {
		if val, ok := params[key]; ok {
			query[key] = val
		}
	}
	got, err := e.FetchOrder(market.Symbol, od.ID, query)
	if err != nil {
		log.Warn("query fill price of order fail", zap.String("symbol", market.Symbol), zap.String("id", od.ID), zap.String("err", err.Short()))
		return od
	}
	if got.Average <= 0 || got.Filled < od.Filled {
		return od
	}
	if got.Filled > od.Filled {
		return got // later executions: the query is the newer state
	}
	od.Average, od.Cost = got.Average, got.Cost
	return od
}
