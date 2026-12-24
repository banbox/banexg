package okx

import (
	"sort"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var (
	okxAlgoOrderTypes    = []string{"conditional", "oco", "trigger", "move_order_stop", "twap", "chase"}
	okxAlgoHistoryStates = []string{"effective", "canceled", "order_failed"}
)

func setOrderID(args map[string]interface{}, orderId string) *errs.Error {
	clientOrderId := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if orderId != "" {
		args[FldOrdId] = orderId
		return nil
	}
	if clientOrderId != "" {
		args[FldClOrdId] = clientOrderId
		return nil
	}
	return errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
}

func parseOrders(e *OKX, items []map[string]interface{}, marketType, symbol string) ([]*banexg.Order, *errs.Error) {
	arr, err := decodeResult[Order](items)
	if err != nil {
		return nil, err
	}
	result := make([]*banexg.Order, 0, len(arr))
	for i, item := range arr {
		order := parseOrder(e, &item, items[i], marketType)
		if order == nil {
			continue
		}
		if symbol != "" && order.Symbol != symbol {
			continue
		}
		result = append(result, order)
	}
	return result, nil
}

func pickOrdersHistoryMethod(args map[string]interface{}, since, until int64) string {
	return pickArchiveMethod(args, since, until, MethodTradeGetOrdersHistory, MethodTradeGetOrdersHistoryArchive)
}

// setSpotMarketSz sizes a spot market order by quote cost when given, else by base amount.
func (e *OKX) setSpotMarketSz(args map[string]interface{}, market *banexg.Market, amount, cost float64) *errs.Error {
	prec, val := e.PrecAmount, amount
	if cost > 0 {
		args[FldTgtCcy] = TgtCcyQuote
		prec, val = e.PrecCost, cost
	}
	res, err := prec(market, val)
	if err != nil {
		return err
	}
	args[FldSz] = strconv.FormatFloat(res, 'f', -1, 64)
	return nil
}

func (e *OKX) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if err = banexg.RejectRenamed(args, "workingType", banexg.ParamTriggerBy, "trailingDelta", banexg.ParamTrailingDistance,
		"selfTradePreventionMode", banexg.ParamSelfTradePrevention); err != nil {
		return nil, err
	}
	if banexg.IsMarketOrder(odType) {
		price = 0 // *_market types never carry a limit price
	} else if args[FldOrderPx] == nil && args[FldTpOrdPx] == nil && args[FldSlOrdPx] == nil {
		if err = banexg.CheckLimitPrice(odType, price); err != nil {
			return nil, err
		}
	}
	triggerBy, err := banexg.PopTriggerBy(args, triggerPxTypes)
	if err != nil {
		return nil, err
	}
	o, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdCost|banexg.OrdPosSide|banexg.OrdTrailing|banexg.OrdSTP|
		banexg.OrdTag|banexg.OrdClosePosition)
	if err != nil {
		return nil, err
	}
	if o.TrailingStep != 0 || o.Trailing {
		return nil, errs.NewMsg(errs.CodeNotSupport, "okx trails by %s or %s only", banexg.ParamCallbackRate, banexg.ParamTrailingDistance)
	}
	explicitStopLoss := o.StopLossPrice != 0
	stopLossPrice, takeProfitPrice, err := o.TypeTriggers(odType)
	if err != nil {
		return nil, err
	}
	if odType == banexg.OdTypeTrailingStopMarket && o.TriggerPrice != 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%s orders activate by %s", odType, banexg.ParamActivationPrice)
	}
	algoOrder := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	ordType, ok := orderTypeMap[odType]
	if !ok {
		if !isAlgoOrderType(odType) {
			return nil, errs.NewMsg(errs.CodeNotSupport, "order type %s is not supported by okx", odType)
		}
		ordType = odType
	}
	if ordType == "limit" {
		switch o.TimeInForce {
		case "", banexg.TimeInForceGTC:
		case banexg.TimeInForceIOC:
			ordType = "ioc"
		case banexg.TimeInForceFOK:
			ordType = "fok"
		default:
			return nil, errs.NewMsg(banexg.TifCode(o.TimeInForce), "timeInForce %s is not supported by okx", o.TimeInForce)
		}
	}
	if o.PostOnly {
		if ordType == "market" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		ordType = "post_only"
	}
	if o.Cost > 0 && !(market.Spot && odType == banexg.OdTypeMarket) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "%s applies to spot market orders only", banexg.ParamCost)
	}
	isAlgo := algoOrder || isAlgoOrderType(odType) || stopLossPrice != 0 || takeProfitPrice != 0
	if !isAlgo && (triggerBy != "" || o.CallbackRate != 0 || o.TrailingDistance != 0 || o.ActivationPrice != 0 || o.ClosePosition) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "triggerBy, trailing options and closePosition need an algo order")
	}
	if isAlgo && (o.PostOnly || ordType == "ioc" || ordType == "fok") {
		return nil, errs.NewMsg(errs.CodeNotSupport, "okx algo orders take no postOnly or timeInForce")
	}
	args[FldInstId] = market.ID
	args[FldSide] = strings.ToLower(side)
	args[FldOrdType] = ordType

	if market.Type == banexg.MarketSpot {
		args[FldTdMode] = TdModeCash
	} else {
		mgnMode := utils.PopMapVal(args, banexg.ParamMarginMode, e.defaultMarginMode(args, market.Symbol))
		args[FldTdMode] = mgnMode
	}
	if o.ClientOrderID != "" {
		if !validateClOrdId(o.ClientOrderID) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "clOrdId must be 1-32 alphanumeric characters")
		}
		args[FldClOrdId] = o.ClientOrderID
	}
	if o.ReduceOnly {
		args[FldReduceOnly] = true
	}
	if o.SelfTradePrevention != "" {
		args[FldStpMode] = o.SelfTradePrevention
	}
	if o.Tag != "" {
		args[FldTag] = o.Tag
	}
	if val, ok := args[ParamBanAmend]; ok {
		args[FldBanAmend] = val
		delete(args, ParamBanAmend)
	}
	if val, ok := args[ParamPxAmendType]; ok {
		args[FldPxAmendType] = val
		delete(args, ParamPxAmendType)
	}
	if market.Spot {
		setTradeQuoteCcy(args, market)
	}
	if market.Contract {
		args[FldPosSide] = posSideReq(o.PositionSide)
	}
	if ordType == "market" && market.Spot {
		if err := e.setSpotMarketSz(args, market, amount, o.Cost); err != nil {
			return nil, err
		}
	} else {
		// For contract markets, convert coin amount to contracts
		// OKX derivatives API expects sz in contract units
		precAmt, err := e.contractSz(market, amount)
		if err != nil {
			return nil, err
		}
		args[FldSz] = strconv.FormatFloat(precAmt, 'f', -1, 64)
	}
	if price > 0 && ordType != "market" {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args[FldPx] = strconv.FormatFloat(precPrice, 'f', -1, 64)
	}

	if isAlgo {
		if explicitStopLoss && odType == banexg.OdTypeStopMarket {
			odType = okxStopLoss
		} else if explicitStopLoss && odType == banexg.OdTypeStopLimit {
			odType = okxStopLossLimit
		}
		if triggerBy != "" {
			if takeProfitPrice != 0 {
				args[FldTpTriggerPxType] = triggerBy
			}
			if stopLossPrice != 0 {
				args[FldSlTriggerPxType] = triggerBy
			}
		}
		send.Mark(o.ClientOrderID)
		return e.createAlgoOrder(market, odType, side, amount, price, args, o, stopLossPrice, takeProfitPrice)
	}

	if _, ok := args[FldTgtCcy]; !ok && ordType == "market" && market.Spot {
		// OKX defaults a spot market buy to quote_ccy, which would read the base amount as cost
		args[FldTgtCcy] = TgtCcyBase
	}
	tryNum := e.GetRetryNum("CreateOrder", 0)
	send.Mark(o.ClientOrderID)
	res := requestRetry[[]OrderResult](e, MethodTradePostOrder, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	if len(res.Result) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "empty order result")
	}
	ord := res.Result[0]
	if ord.SCode != "0" {
		return nil, newOKXError(ord.SCode, ord.SMsg)
	}
	return &banexg.Order{
		ID:            ord.OrdId,
		ClientOrderID: ord.ClOrdId,
		Symbol:        symbol,
		Type:          odType,
		Side:          side,
		Amount:        amount,
		Price:         price,
		Status:        banexg.OdStatusOpen,
	}, nil
}

func (e *OKX) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args[FldInstId] = market.ID
	if err := setOrderID(args, orderId); err != nil {
		return nil, err
	}
	// the order id identifies the position side
	if _, err := e.ParseOrderOpts(args, market, banexg.OrdPosSide); err != nil {
		return nil, err
	}
	if amount > 0 {
		// For contract markets, convert coin amount to contracts
		precAmt, err := e.contractSz(market, amount)
		if err != nil {
			return nil, err
		}
		args[FldNewSz] = strconv.FormatFloat(precAmt, 'f', -1, 64)
	}
	if price > 0 {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args[FldNewPx] = strconv.FormatFloat(precPrice, 'f', -1, 64)
		price = precPrice
	}
	tryNum := e.GetRetryNum("EditOrder", 0)
	res := requestRetry[[]OrderResult](e, MethodTradePostAmendOrder, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	if len(res.Result) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty amend result")
	}
	item := res.Result[0]
	if item.SCode != "0" {
		return nil, newOKXError(item.SCode, item.SMsg)
	}
	return &banexg.Order{
		ID:            item.OrdId,
		ClientOrderID: item.ClOrdId,
		Symbol:        symbol,
		Side:          side,
		Amount:        amount,
		Price:         price,
		Status:        banexg.OdStatusOpen,
	}, nil
}

func (e *OKX) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	algoOrder := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if algoOrder || strings.HasPrefix(id, "algo:") {
		return e.cancelAlgoOrder(id, market, args)
	}
	args[FldInstId] = market.ID
	if err := setOrderID(args, id); err != nil {
		return nil, err
	}
	tryNum := e.GetRetryNum("CancelOrder", 0)
	res := requestRetry[[]OrderResult](e, MethodTradePostCancelOrder, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	if len(res.Result) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty cancel result")
	}
	item := res.Result[0]
	if item.SCode != "0" {
		return nil, newOKXError(item.SCode, item.SMsg)
	}
	return &banexg.Order{
		ID:            item.OrdId,
		ClientOrderID: item.ClOrdId,
		Symbol:        symbol,
		Status:        banexg.OdStatusCanceled,
	}, nil
}

func (e *OKX) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	algoOrder := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if algoOrder || strings.HasPrefix(id, "algo:") {
		return e.fetchAlgoOrder(id, market, args)
	}
	args[FldInstId] = market.ID
	if err := setOrderID(args, id); err != nil {
		return nil, err
	}
	tryNum := e.GetRetryNum("FetchOrder", 1)
	res := requestRetry[[]map[string]interface{}](e, MethodTradeGetOrder, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	if len(res.Result) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "empty order result")
	}
	arr, err := decodeResult[Order](res.Result)
	if err != nil {
		return nil, err
	}
	return parseOrder(e, &arr[0], res.Result[0], market.Type), nil
}

func (e *OKX) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if utils.GetMapVal(params, banexg.ParamFullSnapshot, false) {
		return e.fetchOpenOrderSnapshot(symbol, since, limit, params)
	}
	args := utils.SafeParams(params)
	utils.PopMapVal(args, banexg.ParamFullSnapshot, false)
	algoOrder := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	marketType := ""
	contractType := ""
	var err *errs.Error
	var market *banexg.Market
	if symbol != "" {
		_, market, err = e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, err
		}
		args[FldInstId] = market.ID
		marketType = market.Type
	}
	if marketType == "" {
		marketType, contractType, err = e.LoadArgsMarketType(args)
		if err != nil {
			return nil, err
		}
		instType := instTypeByMarket(marketType, contractType)
		if instType != "" {
			args[FldInstType] = instType
		}
	}
	if limit > 0 {
		if limit > 100 {
			limit = 100
		}
		args[FldLimit] = strconv.Itoa(limit)
	}
	tryNum := e.GetRetryNum("FetchOpenOrders", 1)
	method := MethodTradeGetOrdersPending
	if algoOrder {
		userOrdType := utils.GetMapVal(args, FldOrdType, "")
		if userOrdType != "" {
			method = MethodTradeGetOrdersAlgoPending
			res := requestRetry[[]map[string]interface{}](e, method, args, tryNum)
			if res.Error != nil {
				return nil, res.Error
			}
			return parseAlgoOrders(e, res.Result, marketType, symbol)
		}
		allOrders := make([]*banexg.Order, 0)
		method = MethodTradeGetOrdersAlgoPending
		for _, ordType := range okxAlgoOrderTypes {
			argsClone := utils.SafeParams(args)
			argsClone[FldOrdType] = ordType
			res := requestRetry[[]map[string]interface{}](e, method, argsClone, tryNum)
			if res.Error != nil {
				return nil, res.Error
			}
			orders, err := parseAlgoOrders(e, res.Result, marketType, symbol)
			if err != nil {
				return nil, err
			}
			allOrders = append(allOrders, orders...)
		}
		return allOrders, nil
	}
	res := requestRetry[[]map[string]interface{}](e, method, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	return parseOrders(e, res.Result, marketType, symbol)
}

func (e *OKX) fetchOpenOrderSnapshot(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamFullSnapshot)
	delete(args, banexg.ParamAlgoOrder)
	delete(args, FldOrdType)
	pageLimit := 100
	if limit > 0 {
		pageLimit = min(limit, pageLimit)
	}

	result, err := e.FetchOpenOrders(symbol, since, limit, args)
	if err != nil {
		return nil, err
	}
	if len(result) >= pageLimit {
		return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot reached OKX page limit: %d", pageLimit)
	}
	for _, ordType := range okxAlgoOrderTypes {
		algoArgs := utils.SafeParams(args)
		algoArgs[banexg.ParamAlgoOrder] = true
		algoArgs[FldOrdType] = ordType
		orders, err := e.FetchOpenOrders(symbol, since, limit, algoArgs)
		if err != nil {
			return nil, err
		}
		if len(orders) >= pageLimit {
			return nil, errs.NewMsg(errs.CodeRunTime,
				"open OKX algo order snapshot reached page limit: type=%s limit=%d", ordType, pageLimit)
		}
		result = append(result, orders...)
	}
	if limit > 0 && len(result) >= limit {
		return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot reached caller limit: %d", limit)
	}
	return result, nil
}

func (e *OKX) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	algoOrder := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	marketType := ""
	contractType := ""
	var err *errs.Error
	var market *banexg.Market
	if symbol != "" {
		args, market, err = e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, err
		}
		args[FldInstId] = market.ID
		marketType = market.Type
		if instType := instTypeFromMarket(market); instType != "" {
			args[FldInstType] = instType
		}
	}
	if marketType == "" {
		marketType, contractType, err = e.LoadArgsMarketType(args)
		if err != nil {
			return nil, err
		}
		instType := instTypeByMarket(marketType, contractType)
		if instType == "" {
			return nil, errs.NewMsg(errs.CodeUnsupportMarket, "unsupported market: %v", marketType)
		}
		args[FldInstType] = instType
	}
	if limit > 0 {
		if limit > 100 {
			limit = 100
		}
		args[FldLimit] = strconv.Itoa(limit)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	method := pickOrdersHistoryMethod(args, since, until)
	tryNum := e.GetRetryNum("FetchOrders", 1)
	if algoOrder {
		delete(args, FldBegin)
		delete(args, FldEnd)
		return e.fetchAlgoOrderHistory(args, marketType, symbol, since, until, limit, tryNum)
	}
	if since > 0 {
		args[FldBegin] = strconv.FormatInt(since, 10)
	}
	if until > 0 {
		args[FldEnd] = strconv.FormatInt(until, 10)
	}
	res := requestRetry[[]map[string]interface{}](e, method, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	return parseOrders(e, res.Result, marketType, symbol)
}

func (e *OKX) fetchAlgoOrderHistory(args map[string]interface{}, marketType, symbol string, since, until int64, limit, tryNum int) ([]*banexg.Order, *errs.Error) {
	ordTypes := okxAlgoOrderTypes
	if ordType := utils.GetMapVal(args, FldOrdType, ""); ordType != "" {
		ordTypes = []string{ordType}
	}
	states := okxAlgoHistoryStates
	if state := utils.GetMapVal(args, "state", ""); state != "" {
		states = []string{state}
	} else if utils.GetMapVal(args, FldAlgoId, "") != "" {
		states = []string{""}
	}

	allOrders := make([]*banexg.Order, 0)
	for _, ordType := range ordTypes {
		for _, state := range states {
			query := utils.SafeParams(args)
			query[FldOrdType] = ordType
			if state != "" {
				query["state"] = state
			}
			res := requestRetry[[]map[string]interface{}](e, MethodTradeGetOrdersAlgoHistory, query, tryNum)
			if res.Error != nil {
				return nil, res.Error
			}
			orders, err := parseAlgoOrders(e, res.Result, marketType, symbol)
			if err != nil {
				return nil, err
			}
			allOrders = append(allOrders, orders...)
		}
	}
	return mergeAlgoOrders(allOrders, since, until, limit), nil
}

func mergeAlgoOrders(orders []*banexg.Order, since, until int64, limit int) []*banexg.Order {
	seen := make(map[string]struct{}, len(orders))
	result := make([]*banexg.Order, 0, len(orders))
	for _, order := range orders {
		if order == nil || (since > 0 && order.Timestamp < since) || (until > 0 && order.Timestamp >= until) {
			continue
		}
		if _, exists := seen[order.ID]; exists {
			continue
		}
		seen[order.ID] = struct{}{}
		result = append(result, order)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].Timestamp > result[j].Timestamp
	})
	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result
}

func parseOrder(e *OKX, item *Order, info map[string]interface{}, marketType string) *banexg.Order {
	if item == nil {
		return nil
	}
	if info == nil {
		info = map[string]interface{}{}
	}
	status := mapOrderStatus(item.State)
	orderType, tif, postOnly := mapOrderType(item.OrdType)
	price := parseFloat(item.Px)
	avgPx := parseFloat(item.AvgPx)
	amount := parseFloat(item.Sz)
	filled := parseFloat(item.AccFillSz)
	remaining := 0.0
	if amount > 0 {
		remaining = amount - filled
	}
	orderCost := 0.0
	if item.TgtCcy == TgtCcyQuote {
		// sz is the quote cost (spot market order by quote), not a base amount
		amount, remaining = 0, 0
		if status == banexg.OdStatusFilled {
			amount = filled
		}
	}
	ts := parseInt(item.CTime)
	lastUpdate := parseInt(item.UTime)
	lastTrade := int64(0)
	if filled > 0 {
		if lastUpdate > 0 {
			lastTrade = lastUpdate
		} else {
			lastTrade = ts
		}
	}
	symbol := item.InstId
	market := getMarketByIDAny(e, item.InstId, marketType)
	if market != nil {
		symbol = market.Symbol
		// For contract markets, convert contracts to coins
		if scaledByCtVal(market) {
			amount = amount * market.ContractSize
			filled = filled * market.ContractSize
			remaining = remaining * market.ContractSize
		}
	}
	if filled > 0 && avgPx > 0 {
		orderCost = banexg.FillCost(market, filled, avgPx)
	}
	feeCost := -parseFloat(item.Fee) // OKX: negative is a charge, positive a rebate
	var fee *banexg.Fee
	if feeCost != 0 {
		fee = &banexg.Fee{
			Currency: item.FeeCcy,
			Cost:     feeCost,
		}
	}
	reduceOnly := false
	if val, ok := info["reduceOnly"]; ok {
		switch v := val.(type) {
		case bool:
			reduceOnly = v
		case string:
			reduceOnly = parseBoolStr(v)
		}
	}
	return &banexg.Order{
		Info:                banexg.InfoOf(info),
		ID:                  item.OrdId,
		ClientOrderID:       item.ClOrdId,
		Timestamp:           ts,
		LastTradeTimestamp:  lastTrade,
		LastUpdateTimestamp: lastUpdate,
		Status:              status,
		Symbol:              symbol,
		Type:                orderType,
		TimeInForce:         tif,
		PositionSide:        posSideOut(item.PosSide),
		Side:                strings.ToLower(item.Side),
		Price:               price,
		Average:             avgPx,
		Amount:              amount,
		Cost:                orderCost,
		Filled:              filled,
		Remaining:           remaining,
		PostOnly:            postOnly,
		ReduceOnly:          reduceOnly,
		Fee:                 fee,
	}
}

func mapOrderStatus(status string) string {
	if val, ok := orderStatusMap[status]; ok {
		return val
	}
	return status
}

func mapOrderType(ordType string) (string, string, bool) {
	switch ordType {
	case "fok":
		return banexg.OdTypeLimit, banexg.TimeInForceFOK, false
	case "ioc":
		return banexg.OdTypeLimit, banexg.TimeInForceIOC, false
	case "post_only":
		return banexg.OdTypeLimit, banexg.TimeInForcePO, true
	default:
		if v, ok := okxOrderTypeMap[ordType]; ok {
			return v, "", ordType == "post_only"
		}
	}
	return ordType, "", false
}
