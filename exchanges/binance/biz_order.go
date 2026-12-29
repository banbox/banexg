package binance

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"github.com/shopspring/decimal"
)

func (e *Binance) FetchOrder(symbol, orderId string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	params = utils.SafeParams(params)
	ctx := banexg.ContextFromParams(params)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	isAlgo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	complete := utils.PopMapVal(args, banexg.ParamCompleteOrder, false)
	if complete && (!(market.Linear || market.Inverse) || !market.Swap || isAlgo || strings.HasPrefix(orderId, "algo:")) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "complete order snapshot requires a regular perpetual contract order")
	}
	if isAlgoMarketType(market.Type) && (isAlgo || strings.HasPrefix(orderId, "algo:")) {
		clientOrderId := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
		return e.fetchAlgoOrder(market, orderId, clientOrderId, args)
	}
	args["symbol"] = market.ID
	clientOrderId := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if orderId == "" && clientOrderId == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "FetchOrder needs an order id or %s", banexg.ParamClientOrderId)
	}
	if orderId != "" {
		// An empty orderId is never sent: with only a client id the venue must see origClientOrderId alone.
		args["orderId"] = orderId
	}
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	method := MethodPrivateGetOrder
	if market.Option {
		method = MethodEapiPrivateGetOrder
	} else if market.Linear {
		method = MethodFapiPrivateGetOrder
	} else if market.Inverse {
		method = MethodDapiPrivateGetOrder
	} else if market.Type == banexg.MarketMargin || marginMode != "" {
		method = MethodSapiGetMarginOrder
		if marginMode == "isolated" {
			args["isIsolated"] = true
		}
	}
	if clientOrderId != "" {
		if market.Option {
			args["clientOrderId"] = clientOrderId
		} else {
			args["origClientOrderId"] = clientOrderId
		}
	}
	tryNum := e.GetRetryNum("FetchOrder", 1)
	rsp := e.RequestApiRetry(ctx, method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	switch method {
	case MethodPrivateGetOrder:
		return parseOrder[*SpotOrder](mapSymbol, rsp)
	case MethodEapiPrivateGetOrder:
		return e.parseOptionOrder(mapSymbol, rsp)
	case MethodFapiPrivateGetOrder:
		order, err := parseOrder[*FutureOrder](mapSymbol, rsp)
		if err != nil || !complete {
			return order, err
		}
		return e.completeContractOrder(ctx, market, order, args, tryNum)
	case MethodDapiPrivateGetOrder:
		order, err := e.parseInverseOrder(mapSymbol, rsp)
		if err != nil || !complete {
			return order, err
		}
		return e.completeContractOrder(ctx, market, order, args, tryNum)
	case MethodSapiGetMarginOrder:
		return parseOrder[*MarginOrder](mapSymbol, rsp)
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "not support order method %s", method)
	}
}

// completeContractOrder joins the order snapshot with every individual execution, which is the only place the
// venue reports commissions. A moving or incomplete execution history is rejected; callers can query again
// without submitting another order. USD-M snapshots carry the quote amount (cumQuote); COIN-M ones only the coin
// amount (cumBase), so there Cost is the face value of the contracts and completeness rests on the quantity.
func (e *Binance) completeContractOrder(ctx context.Context, market *banexg.Market, order *banexg.Order, orderArgs map[string]interface{}, retryNum int) (*banexg.Order, *errs.Error) {
	status := utils.GetMapVal(order.Info.Map(), "status", "")
	if _, ok := orderStateMap[status]; !ok {
		return nil, errs.NewMsg(errs.CodeInvalidData, "missing or unsupported complete order status: %s", order.ID)
	}
	filled, qtyErr := decimal.NewFromString(utils.GetMapVal(order.Info.Map(), "executedQty", ""))
	costKey, tradesMethod := "cumQuote", MethodFapiPrivateGetUserTrades
	if market.Inverse {
		costKey, tradesMethod = "cumBase", MethodDapiPrivateGetUserTrades
	}
	cost, costErr := decimal.NewFromString(utils.GetMapVal(order.Info.Map(), costKey, ""))
	amount, amountErr := decimal.NewFromString(utils.GetMapVal(order.Info.Map(), "origQty", ""))
	orderID, idErr := strconv.ParseInt(order.ID, 10, 64)
	if qtyErr != nil || costErr != nil || amountErr != nil || idErr != nil || orderID <= 0 || filled.IsNegative() || cost.IsNegative() || !amount.IsPositive() || filled.GreaterThan(amount) || market.Settle == "" || order.LastUpdateTimestamp <= 0 {
		return nil, errs.NewMsg(errs.CodeInvalidData, "invalid complete order snapshot: %s", order.ID)
	}
	if status == OdStatusFilled && !filled.Equal(amount) || status == OdStatusNew && !filled.IsZero() || status == OdStatusPartiallyFilled && (!filled.IsPositive() || !filled.LessThan(amount)) {
		return nil, errs.NewMsg(errs.CodeInvalidData, "order status contradicts cumulative fill: %s", order.ID)
	}
	order.Fee = &banexg.Fee{Currency: market.Settle}
	if filled.IsZero() {
		if !cost.IsZero() {
			return nil, errs.NewMsg(errs.CodeInvalidData, "zero-fill order has nonzero cost: %s", order.ID)
		}
		order.LastTradeTimestamp = 0
		return order, nil
	}
	args := map[string]interface{}{"symbol": market.ID, "orderId": order.ID, "limit": 1000}
	if account, ok := orderArgs[banexg.ParamAccount]; ok {
		args[banexg.ParamAccount] = account
	}
	quantity, quote := decimal.Zero, decimal.Zero
	var fees []*banexg.Fee
	var cursor int64 = -1
	seen := make(map[int64]bool)
	order.Trades = nil
	order.LastTradeTimestamp = 0
	for {
		rsp := e.RequestApiRetry(ctx, tradesMethod, args, retryNum)
		if rsp.Error != nil {
			return nil, rsp.Error
		}
		var trades []struct {
			ID              int64  `json:"id"`
			OrderID         int64  `json:"orderId"`
			Symbol          string `json:"symbol"`
			Qty             string `json:"qty"`
			Price           string `json:"price"`
			QuoteQty        string `json:"quoteQty"`
			Commission      string `json:"commission"`
			CommissionAsset string `json:"commissionAsset"`
			Time            int64  `json:"time"`
			Side            string `json:"side"`
			Maker           bool   `json:"maker"`
		}
		if err := utils.UnmarshalString(rsp.Content, &trades, utils.JsonNumDefault); err != nil {
			return nil, errs.New(errs.CodeInvalidData, err)
		}
		lastID := cursor
		for _, trade := range trades {
			qty, qErr := decimal.NewFromString(trade.Qty)
			commission, fErr := decimal.NewFromString(trade.Commission)
			price, pErr := decimal.NewFromString(trade.Price)
			var quoteQty decimal.Decimal
			var cErr error
			if market.Inverse {
				quoteQty = decimal.NewFromFloat(banexg.FillCost(market, qty.InexactFloat64(), price.InexactFloat64()))
			} else {
				quoteQty, cErr = decimal.NewFromString(trade.QuoteQty)
			}
			if qErr != nil || cErr != nil || fErr != nil || pErr != nil || !qty.IsPositive() || !price.IsPositive() || quoteQty.IsNegative() || trade.Time <= 0 || trade.Time > order.LastUpdateTimestamp || trade.Symbol != market.ID || strconv.FormatInt(trade.OrderID, 10) != order.ID || trade.CommissionAsset == "" || trade.ID < 0 || trade.ID <= cursor || seen[trade.ID] {
				return nil, errs.NewMsg(errs.CodeInvalidData, "incomplete or invalid execution history for order %s", order.ID)
			}
			seen[trade.ID] = true
			lastID = max(lastID, trade.ID)
			quantity = quantity.Add(qty)
			quote = quote.Add(quoteQty)
			// the commission may be charged in another asset than the settlement one (BNB discount)
			fee := &banexg.Fee{IsMaker: trade.Maker, Currency: e.SafeCurrencyCode(trade.CommissionAsset), Cost: commission.InexactFloat64()}
			switch {
			case fee.Currency != market.Settle: // no price to value it in quote
			case market.Inverse: // a COIN-M commission is in coin, its quote value follows the fill price
				fee.QuoteCost = commission.Mul(price).InexactFloat64()
			default:
				fee.QuoteCost = fee.Cost
			}
			fees = append(fees, fee)
			order.LastTradeTimestamp = max(order.LastTradeTimestamp, trade.Time)
			order.Trades = append(order.Trades, &banexg.Trade{ID: strconv.FormatInt(trade.ID, 10), Order: order.ID, Symbol: market.Symbol, Amount: qty.InexactFloat64(), Price: price.InexactFloat64(), Cost: quoteQty.InexactFloat64(), Timestamp: trade.Time, Side: strings.ToLower(trade.Side), Maker: trade.Maker, Fee: fee})
		}
		if quantity.GreaterThan(filled) || !market.Inverse && quote.GreaterThan(cost) {
			return nil, errs.NewMsg(errs.CodeInvalidData, "execution history exceeds order snapshot: %s", order.ID)
		}
		if len(trades) < 1000 {
			break
		}
		if lastID <= cursor || lastID == int64(^uint64(0)>>1) {
			return nil, errs.NewMsg(errs.CodeInvalidData, "invalid execution pagination: %s", order.ID)
		}
		cursor = lastID
		args["fromId"] = cursor + 1
	}
	if !quantity.Equal(filled) || !market.Inverse && !quote.Equal(cost) {
		return nil, errs.NewMsg(errs.CodeInvalidData, "incomplete execution history for order %s", order.ID)
	}
	order.Fee = banexg.SumFees(fees)
	order.Fee.IsMaker = false // per trade
	if !market.Inverse {
		order.Average = cost.Div(filled).InexactFloat64()
	}
	order.Remaining = amount.Sub(filled).InexactFloat64()
	return order, nil
}

/*
FetchOrders 获取自己的订单
symbol: 必填，币种
*/
func (e *Binance) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	method := MethodPrivateGetAllOrders
	if market.Option {
		method = MethodEapiPrivateGetHistoryOrders
	} else if market.Linear {
		method = MethodFapiPrivateGetAllOrders
	} else if market.Inverse {
		method = MethodDapiPrivateGetAllOrders
	} else if market.Type == banexg.MarketMargin || marginMode != "" {
		method = MethodSapiGetMarginAllOrders
		if marginMode == "isolated" {
			args["isIsolated"] = true
		}
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	loopArgNum := 0
	if until > 0 {
		args["endTime"] = until
		loopArgNum += 1
	}
	if since > 0 {
		args["startTime"] = since
		loopArgNum += 1
	}
	if limit > 0 {
		args["limit"] = limit
		loopArgNum += 1
	}
	if isAlgoMarketType(market.Type) && utils.PopMapVal(args, banexg.ParamAlgoOrder, false) {
		return e.fetchAlgoOrders(args, market)
	}
	loopIntv := utils.PopMapVal(args, banexg.ParamLoopIntv, int64(0))
	if loopIntv <= 0 {
		return e.doFetchOrders(args, method, market)
	}
	dirt := utils.PopMapVal(args, banexg.ParamDirection, "")
	if loopArgNum == 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "one of since/limit/until is required")
	}
	if until == 0 {
		until = bntp.UTCStamp()
	}

	var result []*banexg.Order
	if dirt == "" && since == 0 || dirt == "endToStart" {
		// 从后往前滚动
		curEnd := until
		for {
			curStart := max(since, curEnd-loopIntv)
			args["startTime"] = curStart
			args["endTime"] = curEnd
			odList, err := e.doFetchOrders(args, method, market)
			result = append(result, odList...)
			if err != nil {
				return result, err
			}
			if curStart <= since || limit > 0 && len(result) >= limit {
				return result, nil
			}
			curEnd = curStart
		}
	} else {
		// 从前往后滚动
		curStart := since
		for {
			curEnd := min(until, curStart+loopIntv)
			args["startTime"] = curStart
			args["endTime"] = curEnd
			odList, err := e.doFetchOrders(args, method, market)
			result = append(result, odList...)
			if err != nil {
				return result, err
			}
			if curEnd >= until || limit > 0 && len(result) >= limit {
				return result, nil
			}
			curStart = curEnd
		}
	}
}

func (e *Binance) doFetchOrders(args map[string]interface{}, method string, market *banexg.Market) ([]*banexg.Order, *errs.Error) {
	tryNum := e.GetRetryNum("FetchOrders", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	switch method {
	case MethodPrivateGetAllOrders:
		return parseOrders[*SpotOrder](mapSymbol, rsp)
	case MethodEapiPrivateGetHistoryOrders:
		return e.parseOptionOrders(mapSymbol, rsp)
	case MethodFapiPrivateGetAllOrders:
		return parseOrders[*FutureOrder](mapSymbol, rsp)
	case MethodDapiPrivateGetAllOrders:
		return e.parseInverseOrders(mapSymbol, rsp)
	case MethodSapiGetMarginAllOrders:
		return parseOrders[*MarginOrder](mapSymbol, rsp)
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "not support order method %s", method)
	}
}

/*
FetchOpenOrders

:see: https://binance-docs.github.io/apidocs/spot/en/#cancel-an-existing-order-and-send-a-new-order-trade
:see: https://binance-docs.github.io/apidocs/futures/en/#current-all-open-orders-user_data
:see: https://binance-docs.github.io/apidocs/delivery/en/#current-all-open-orders-user_data
:see: https://binance-docs.github.io/apidocs/voptions/en/#query-current-open-option-orders-user_data
fetch all unfilled currently open orders
:see: https://binance-docs.github.io/apidocs/spot/en/#current-open-orders-user_data
:see: https://binance-docs.github.io/apidocs/futures/en/#current-all-open-orders-user_data
:see: https://binance-docs.github.io/apidocs/delivery/en/#current-all-open-orders-user_data
:see: https://binance-docs.github.io/apidocs/voptions/en/#query-current-open-option-orders-user_data
:see: https://binance-docs.github.io/apidocs/spot/en/#query-margin-account-39-s-open-orders-user_data
:param str symbol: unified market symbol
:param int [since]: the earliest time in ms to fetch open orders for
:param int [limit]: the maximum number of open orders structures to retrieve
:param dict [params]: extra parameters specific to the exchange API endpoint
:param str [params.marginMode]: 'cross' or 'isolated', for spot margin trading
:returns Order[]: a list of `order structures <https://docs.ccxt.com/#/?id=order-structure>`
*/
func (e *Binance) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if utils.GetMapVal(params, banexg.ParamFullSnapshot, false) {
		return e.fetchOpenOrderSnapshot(symbol, since, limit, params)
	}
	params = utils.SafeParams(params)
	ctx := banexg.ContextFromParams(params)
	var args map[string]interface{}
	var marketType string
	var market *banexg.Market
	if symbol != "" {
		var argsIn map[string]interface{}
		var err *errs.Error
		argsIn, market, err = e.LoadArgsMarket(symbol, params)
		if err != nil {
			return nil, err
		}
		args = argsIn
		args["symbol"] = market.ID
		marketType = market.Type
	} else {
		args = utils.SafeParams(params)
		marketType, _ = e.GetArgsMarketType(args, "")
	}
	if isAlgoMarketType(marketType) && utils.PopMapVal(args, banexg.ParamAlgoOrder, false) {
		args[banexg.ParamContext] = ctx
		return e.fetchAlgoOpenOrders(args, marketType, market)
	}
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	method := MethodPrivateGetOpenOrders
	if marketType == banexg.MarketOption {
		method = MethodEapiPrivateGetOpenOrders
		if since > 0 {
			args["startTime"] = since
		}
		if limit > 0 {
			args["limit"] = limit
		}
	} else if marketType == banexg.MarketLinear {
		method = MethodFapiPrivateGetOpenOrders
	} else if marketType == banexg.MarketInverse {
		method = MethodDapiPrivateGetOpenOrders
	} else if marketType == banexg.MarketMargin || marginMode != "" {
		method = MethodSapiGetMarginOpenOrders
		if marginMode == banexg.MarginIsolated {
			args["isIsolated"] = true
			if symbol == "" {
				return nil, errs.NewMsg(errs.CodeParamRequired, "FetchOpenOrders requires a symbol for isolated markets")
			}
		}
	}
	tryNum := e.GetRetryNum("FetchOpenOrders", 1)
	rsp := e.RequestApiRetry(ctx, method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var marketMap = make(map[string]*banexg.Market)
	var mapSymbol = func(mid string) string {
		if market, ok := marketMap[mid]; ok {
			return market.Symbol
		}
		market := e.MarketByID(mid, marketType)
		marketMap[mid] = market
		return market.Symbol
	}
	switch method {
	case MethodPrivateGetOpenOrders:
		return parseOrders[*SpotOrder](mapSymbol, rsp)
	case MethodEapiPrivateGetOpenOrders:
		return e.parseOptionOrders(mapSymbol, rsp)
	case MethodFapiPrivateGetOpenOrders:
		return parseOrders[*FutureOrder](mapSymbol, rsp)
	case MethodDapiPrivateGetOpenOrders:
		return e.parseInverseOrders(mapSymbol, rsp)
	case MethodSapiGetMarginOpenOrders:
		return parseOrders[*MarginOrder](mapSymbol, rsp)
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "not support order method %s", method)
	}
}

func (e *Binance) fetchOpenOrderSnapshot(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	ctx := banexg.ContextFromParams(args)
	delete(args, banexg.ParamFullSnapshot)
	delete(args, banexg.ParamAlgoOrder)
	regularArgs := utils.SafeParams(args)
	regularArgs[banexg.ParamContext] = ctx
	orders, err := e.FetchOpenOrders(symbol, since, limit, regularArgs)
	if err != nil {
		return nil, err
	}

	marketType := ""
	if symbol != "" {
		market, marketErr := e.GetMarket(symbol)
		if marketErr != nil {
			return nil, marketErr
		}
		marketType = market.Type
	} else {
		marketType, _ = e.GetArgsMarketType(utils.SafeParams(args), "")
	}
	if marketType == banexg.MarketLinear && !e.NoAlgoOrder {
		algoArgs := utils.SafeParams(args)
		algoArgs[banexg.ParamContext] = ctx
		algoArgs[banexg.ParamAlgoOrder] = true
		algoOrders, algoErr := e.FetchOpenOrders(symbol, since, limit, algoArgs)
		if algoErr != nil {
			return nil, algoErr
		}
		orders = append(orders, algoOrders...)
	}
	if limit > 0 && len(orders) >= limit {
		return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot reached caller limit: %d", limit)
	}
	return orders, nil
}

func (e *Binance) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	o, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPosSide)
	if err != nil {
		return nil, err
	}
	if o.TimeInForce != "" {
		args["timeInForce"] = o.TimeInForce
	}
	if o.PositionSide != "" {
		args["positionSide"] = strings.ToUpper(o.PositionSide)
	}
	clientOrderId := o.ClientOrderID
	if market.Type == banexg.MarketSpot {
		return e.editSpotOrder(args, market, orderId, clientOrderId, side, amount, price)
	}
	args["symbol"] = market.ID
	args["side"] = strings.ToUpper(side)
	amtStr, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	priceStr, err := e.PrecPrice(market, price)
	if err != nil {
		return nil, err
	}
	args["quantity"] = amtStr
	args["price"] = priceStr
	if clientOrderId != "" {
		args["origClientOrderId"] = clientOrderId
	} else {
		args["orderId"] = orderId
	}
	var method string
	if market.Option {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "EditOrder not available in option market")
	} else if market.Linear {
		method = MethodFapiPrivatePutOrder
	} else if market.Inverse {
		method = MethodDapiPrivatePutOrder
	} else {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "EditOrder not available in margin market")
	}
	tryNum := e.GetRetryNum("EditOrder", 0)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	if method == MethodFapiPrivatePutOrder {
		od, err := parseOrder[*FutureOrder](mapSymbol, rsp)
		return e.withFillPrice(market, od, params), err
	} else if method == MethodDapiPrivatePutOrder {
		od, err := e.parseInverseOrder(mapSymbol, rsp)
		return e.withFillPrice(market, od, params), err
	} else {
		return nil, errs.NewMsg(errs.CodeRunTime, "invalid method for EditOrder: %s", method)
	}
}

/*
CancelOrder
cancels an open order

	:see: https://binance-docs.github.io/apidocs/spot/en/#cancel-order-trade
	:see: https://binance-docs.github.io/apidocs/futures/en/#cancel-order-trade
	:see: https://binance-docs.github.io/apidocs/delivery/en/#cancel-order-trade
	:see: https://binance-docs.github.io/apidocs/voptions/en/#cancel-option-order-trade
	:see: https://binance-docs.github.io/apidocs/spot/en/#margin-account-cancel-order-trade
	:param str id: order id
	:param str symbol: unified symbol of the market the order was made in
	:param dict [params]: extra parameters specific to the exchange API endpoint
	:returns dict: An `order structure <https://docs.ccxt.com/#/?id=order-structure>`
*/
func (e *Binance) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	marginMode := utils.PopMapVal(args, banexg.ParamMarginMode, "")
	clientOrderId := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	args["symbol"] = market.ID
	if clientOrderId != "" {
		if market.Option {
			args["clientOrderId"] = clientOrderId
		} else {
			args["origClientOrderId"] = clientOrderId
		}
	} else {
		args["orderId"] = id
	}
	method := MethodPrivateDeleteOrder
	if market.Option {
		method = MethodEapiPrivateDeleteOrder
	} else if market.Linear || market.Inverse {
		isAlgoOrder := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
		if isAlgoOrder || strings.HasPrefix(id, "algo:") {
			return e.cancelAlgoOrder(id, clientOrderId, market)
		}
		method = algoMethod(market.Linear, MethodFapiPrivateDeleteOrder, MethodDapiPrivateDeleteOrder)
	} else if market.Type == banexg.MarketMargin || marginMode != "" {
		method = MethodSapiDeleteMarginOrder
		if marginMode == "isolated" {
			args["isIsolated"] = true
		}
	}
	tryNum := e.GetRetryNum("CancelOrder", 0)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	if method == MethodFapiPrivateDeleteOrder {
		od, err := parseOrder[*FutureOrder](mapSymbol, rsp)
		return e.withFillPrice(market, od, params), err
	} else if method == MethodDapiPrivateDeleteOrder {
		od, err := e.parseInverseOrder(mapSymbol, rsp)
		return e.withFillPrice(market, od, params), err
	} else if method == MethodEapiPrivateDeleteOrder {
		return e.parseOptionOrder(mapSymbol, rsp)
	} else {
		// spot margin sor
		return parseOrder[*SpotOrder](mapSymbol, rsp)
	}
}

func parseOrders[T IBnbOrder](mapSymbol func(string) string, rsp *banexg.HttpRes) ([]*banexg.Order, *errs.Error) {
	if strings.TrimSpace(rsp.Content) == "null" {
		return nil, errs.NewMsg(errs.CodeInvalidData, "null order inventory is not a complete snapshot")
	}
	var data = make([]T, 0)
	rawList, err := utils.UnmarshalStringMapArr(rsp.Content, &data)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	var result = make([]*banexg.Order, len(data))
	for i, item := range data {
		result[i] = completeOrderQuantities(item.ToStdOrder(mapSymbol, rawList[i]))
	}
	return result, nil
}

// completeOrderQuantities derives Remaining and Average, which the exchange does not return for most spot responses
func completeOrderQuantities(od *banexg.Order) *banexg.Order {
	if od.Remaining == 0 && od.Amount > od.Filled && (od.Status == banexg.OdStatusOpen || od.Status == banexg.OdStatusPartFilled) {
		od.Remaining = decimal.NewFromFloat(od.Amount).Sub(decimal.NewFromFloat(od.Filled)).InexactFloat64()
	}
	if od.Average == 0 && od.Filled > 0 && od.Cost > 0 {
		od.Average = od.Cost / od.Filled
	}
	return od
}

func parseOrder[T IBnbOrder](mapSymbol func(string) string, rsp *banexg.HttpRes) (*banexg.Order, *errs.Error) {
	var data = new(T)
	raw, err := utils.UnmarshalStringMap(rsp.Content, &data)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	order := completeOrderQuantities((*data).ToStdOrder(mapSymbol, raw))
	if order.ID == "0" || order.ID == "" || order.ID == "algo:0" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "order answer has no orderId")
	}
	return order, nil
}

var orderStateMap = map[string]string{
	OdStatusNew:             banexg.OdStatusOpen,
	OdStatusAccept:          banexg.OdStatusOpen,
	OdStatusPartiallyFilled: banexg.OdStatusPartFilled,
	OdStatusFilled:          banexg.OdStatusFilled,
	OdStatusCanceled:        banexg.OdStatusCanceled,
	OdStatusCancelled:       banexg.OdStatusCanceled,
	OdStatusPendingCancel:   banexg.OdStatusCanceling,
	OdStatusReject:          banexg.OdStatusRejected,
	OdStatusExpired:         banexg.OdStatusExpired,
	OdStatusExpiredInMatch:  banexg.OdStatusExpired,
	// algo order statuses: the triggered order is placed and may still be live
	"TRIGGERING": banexg.OdStatusOpen,
	"TRIGGERED":  banexg.OdStatusOpen,
}

func mapOrderStatus(status string) string {
	if val, ok := orderStateMap[status]; ok {
		return val
	}
	return status
}

func (o *OrderBase) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	status := mapOrderStatus(o.Status)
	filled, _ := strconv.ParseFloat(o.ExecutedQty, 64)
	lastTradeTimestamp := int64(0)
	if filled > 0 && status == banexg.OdStatusOpen || status == banexg.OdStatusFilled {
		lastTradeTimestamp = o.UpdateTime
	}
	postOnly := strings.ToLower(o.Type) == bnLimitMaker
	timeInForce := o.TimeInForce
	if timeInForce == "GTX" {
		//GTX means "Good Till Crossing" and is an equivalent way of saying Post Only
		timeInForce = "PO"
	}
	if timeInForce == "PO" {
		postOnly = true
	}
	price, _ := strconv.ParseFloat(o.Price, 64)
	return &banexg.Order{
		ID:                  strconv.Itoa(o.OrderId),
		ClientOrderID:       o.ClientOrderId,
		LastTradeTimestamp:  lastTradeTimestamp,
		LastUpdateTimestamp: o.UpdateTime,
		Type:                stdOrderType(o.Type, price),
		TimeInForce:         timeInForce,
		PostOnly:            postOnly,
		Side:                strings.ToLower(o.Side),
		Price:               price,
		Filled:              filled,
		Status:              status,
		Symbol:              mapSymbol(o.Symbol),
		Trades:              make([]*banexg.Trade, 0),
	}
}

func (o *SpotBase) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	timeStamp := int64(0)
	if o.Time > 0 {
		timeStamp = o.Time
	} else if o.TransactTime > 0 {
		timeStamp = o.TransactTime
	} else if o.UpdateTime > 0 {
		timeStamp = o.UpdateTime
	}
	stopPrice, _ := strconv.ParseFloat(o.StopPrice, 64)
	amount, _ := strconv.ParseFloat(o.OrigQty, 64)
	cost, _ := strconv.ParseFloat(o.CummulativeQuoteQty, 64)
	result := o.OrderBase.ToStdOrder(mapSymbol, info)
	result.Timestamp = timeStamp
	result.Datetime = utils.ISO8601(timeStamp)
	result.TriggerPrice = stopPrice
	result.Amount = amount
	result.Cost = cost
	return result
}

func (o *SpotOrder) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	result := o.SpotBase.ToStdOrder(mapSymbol, info)
	result.Info = info
	timeStamp := int64(0)
	if o.Time > 0 {
		timeStamp = o.Time
	} else if o.WorkingTime > 0 {
		timeStamp = o.WorkingTime
	} else if o.TransactTime > 0 {
		timeStamp = o.TransactTime
	} else if o.UpdateTime > 0 {
		timeStamp = o.UpdateTime
	}
	result.Timestamp = timeStamp
	result.Datetime = utils.ISO8601(timeStamp)
	// calc fee and average from trades
	average, filled, fee := calcFills(o.Fills, result.Symbol)
	if filled > 0 {
		result.Average = average
		if result.Price == 0 {
			result.Price = average
		}
		result.Filled = filled
		result.Fee = fee
	}
	return result
}

func (o *MarginOrder) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	result := o.SpotBase.ToStdOrder(mapSymbol, info)
	result.Info = info
	return result
}

func (o *OptionOrder) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	timeStamp := cmp.Or(o.CreateTime, o.CreateDate, o.UpdateTime)
	avgPrice, _ := strconv.ParseFloat(o.AvgPrice, 64)
	result := o.OrderBase.ToStdOrder(mapSymbol, info)
	result.Info = info
	result.Timestamp = timeStamp
	result.Datetime = utils.ISO8601(timeStamp)
	result.ReduceOnly = o.ReduceOnly
	result.Average = avgPrice
	result.Amount = float64(o.Quantity)
	result.Fee = &banexg.Fee{Currency: o.QuoteAsset, Cost: float64(o.Fee), QuoteCost: float64(o.Fee)}
	result.PostOnly = o.PostOnly || result.PostOnly // or timeInForce GTX
	return result
}

func (o *FutureBase) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	timeStamp := o.Time
	if timeStamp == 0 {
		timeStamp = o.UpdateTime
	}
	stopPrice, _ := strconv.ParseFloat(o.StopPrice, 64)
	avgPrice, _ := strconv.ParseFloat(o.AvgPrice, 64)
	amount, _ := strconv.ParseFloat(o.OrigQty, 64)
	result := o.OrderBase.ToStdOrder(mapSymbol, info)
	result.Timestamp = timeStamp
	result.Datetime = utils.ISO8601(timeStamp)
	result.ReduceOnly = o.ReduceOnly
	result.Average = avgPrice
	result.Amount = amount
	result.TriggerPrice = stopPrice
	result.PositionSide = strings.ToLower(o.PositionSide)
	return result
}

func (o *FutureOrder) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	cost, _ := strconv.ParseFloat(o.CumQuote, 64)
	result := o.FutureBase.ToStdOrder(mapSymbol, info)
	result.Info = info
	result.Cost = cost
	return result
}

func (o *AlgoOrder) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	timeStamp := o.CreateTime
	if timeStamp == 0 {
		timeStamp = o.UpdateTime
	}
	stopPrice, _ := strconv.ParseFloat(o.TriggerPrice, 64)
	price, _ := strconv.ParseFloat(o.Price, 64)
	amount, _ := strconv.ParseFloat(o.Quantity, 64)
	orderType := stdOrderType(o.OrderType, price)
	status := mapOrderStatus(o.AlgoStatus)
	if o.AlgoStatus == "FINISHED" {
		// finished with a filled triggered order (actualPrice > 0) is filled, otherwise nothing executed
		actualPrice, _ := strconv.ParseFloat(o.ActualPrice, 64)
		status = banexg.OdStatusCanceled
		if o.ActualOrderId != "" && actualPrice > 0 {
			status = banexg.OdStatusFilled
		}
	}
	return &banexg.Order{
		ID:                  fmt.Sprintf("algo:%d", o.AlgoId),
		ClientOrderID:       o.ClientAlgoId,
		LastTradeTimestamp:  0,
		LastUpdateTimestamp: o.UpdateTime,
		Type:                orderType,
		TimeInForce:         o.TimeInForce,
		Side:                strings.ToLower(o.Side),
		Price:               price,
		Amount:              amount,
		Status:              status,
		Symbol:              mapSymbol(o.Symbol),
		ReduceOnly:          o.ReduceOnly,
		TriggerPrice:        stopPrice,
		PositionSide:        strings.ToLower(o.PositionSide),
		Trades:              make([]*banexg.Trade, 0),
		Info:                info,
		Timestamp:           timeStamp,
		Datetime:            utils.ISO8601(timeStamp),
	}
}

func (o *InverseOrder) ToStdOrder(mapSymbol func(string) string, info *banexg.Info) *banexg.Order {
	result := o.FutureBase.ToStdOrder(mapSymbol, info)
	result.Info = info
	return result // Cost needs the contract size, see setInverseCost
}

// setInverseCost sets the Cost of coin-margined orders to the quote face value of the fills (contracts x
// ContractSize); the response only carries cumBase, the filled value in coin.
func (e *Binance) setInverseCost(od *banexg.Order) *banexg.Order {
	if market, err := e.GetMarket(od.Symbol); err == nil {
		od.Cost = banexg.FillCost(market, od.Filled, od.Average)
	}
	return od
}

func (e *Binance) parseInverseOrder(mapSymbol func(string) string, rsp *banexg.HttpRes) (*banexg.Order, *errs.Error) {
	od, err := parseOrder[*InverseOrder](mapSymbol, rsp)
	if err != nil {
		return nil, err
	}
	return e.setInverseCost(od), nil
}

func (e *Binance) parseInverseOrders(mapSymbol func(string) string, rsp *banexg.HttpRes) ([]*banexg.Order, *errs.Error) {
	ods, err := parseOrders[*InverseOrder](mapSymbol, rsp)
	for _, od := range ods {
		e.setInverseCost(od)
	}
	return ods, err
}

// calcFills returns the average price, quantity and fee of the fills of a spot order; symbol is BASE/QUOTE.
func calcFills(fills []*SpotFill, symbol string) (float64, float64, *banexg.Fee) {
	if len(fills) == 0 {
		return 0, 0, nil
	}
	base, quoteCode, _ := strings.Cut(symbol, "/")
	var totCost, totAmt = float64(0), float64(0)
	fees := make([]*banexg.Fee, 0, len(fills))
	for _, f := range fills {
		price, _ := strconv.ParseFloat(f.Price, 64)
		qty, _ := strconv.ParseFloat(f.Qty, 64)
		feeCost, _ := strconv.ParseFloat(f.Commission, 64)
		fee := &banexg.Fee{Currency: f.CommissionAsset, Cost: feeCost}
		switch f.CommissionAsset {
		case base:
			fee.QuoteCost = feeCost * price
		case quoteCode:
			fee.QuoteCost = feeCost
		}
		fees = append(fees, fee)
		totAmt += qty
		totCost += qty * price
	}
	average := float64(0)
	if totAmt > 0 {
		average = totCost / totAmt
	}
	return average, totAmt, banexg.SumFees(fees)
}
