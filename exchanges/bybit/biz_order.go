package bybit

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func bybitSide(side string) (string, *errs.Error) {
	switch strings.ToLower(strings.TrimSpace(side)) {
	case "buy":
		return "Buy", nil
	case "sell":
		return "Sell", nil
	default:
		return "", errs.NewMsg(errs.CodeParamInvalid, "invalid side: %s", side)
	}
}

func bybitPositionIdx(posSide string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(posSide)) {
	case "", "net", "both":
		return 0, true
	case banexg.PosSideLong:
		return 1, true
	case banexg.PosSideShort:
		return 2, true
	default:
		return 0, false
	}
}

// ensureBybitPositionIdx applies positionSide -> positionIdx mapping (if any) and
// sets Bybit default positionIdx=0 (one-way) when missing.
func ensureBybitPositionIdx(args map[string]interface{}) *errs.Error {
	if args == nil {
		return nil
	}
	// Map positionSide -> positionIdx for hedge mode; default is one-way mode (positionIdx=0).
	if err := applyBybitPositionIdx(args); err != nil {
		return err
	}
	if _, ok := args["positionIdx"]; !ok {
		args["positionIdx"] = 0
	}
	return nil
}

// applyBybitPositionIdx maps banexg.ParamPositionSide into Bybit's positionIdx when positionIdx is not provided.
// Bybit V5 uses positionIdx: 0(one-way), 1(hedge buy/long), 2(hedge sell/short).
func applyBybitPositionIdx(args map[string]interface{}) *errs.Error {
	if args == nil {
		return nil
	}
	// If user already sets positionIdx explicitly, keep it and drop positionSide to avoid ambiguity.
	if _, ok := args["positionIdx"]; ok {
		utils.PopMapVal(args, banexg.ParamPositionSide, "")
		return nil
	}
	raw, ok := args[banexg.ParamPositionSide]
	if !ok {
		return nil
	}
	delete(args, banexg.ParamPositionSide)
	posSide, ok := raw.(string)
	if !ok {
		return errs.NewMsg(errs.CodeParamInvalid, "positionSide must be a string")
	}
	idx, ok := bybitPositionIdx(posSide)
	if !ok {
		return errs.NewMsg(errs.CodeParamInvalid, "invalid positionSide: %s", posSide)
	}
	args["positionIdx"] = idx
	return nil
}

func bybitPositionModeMismatch(err *errs.Error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Message())
	return err.Code == errs.CodePositionModeConflict && strings.Contains(msg, "position")
}

func normalizeBybitTimeInForce(tif string) string {
	if tif == "" {
		return ""
	}
	switch strings.ToUpper(strings.TrimSpace(tif)) {
	case banexg.TimeInForcePO:
		return "PostOnly"
	case "POSTONLY":
		return "PostOnly"
	case banexg.TimeInForceGTC:
		return banexg.TimeInForceGTC
	case banexg.TimeInForceIOC:
		return banexg.TimeInForceIOC
	case banexg.TimeInForceFOK:
		return banexg.TimeInForceFOK
	default:
		return tif
	}
}

func parseBybitTimeInForce(tif string) string {
	switch strings.TrimSpace(tif) {
	case "PostOnly":
		return banexg.TimeInForcePO
	case "GoodTillCancel":
		return banexg.TimeInForceGTC
	case "ImmediateOrCancel":
		return banexg.TimeInForceIOC
	case "FillOrKill":
		return banexg.TimeInForceFOK
	case banexg.TimeInForceGTC, banexg.TimeInForceIOC, banexg.TimeInForceFOK:
		return tif
	default:
		return tif
	}
}

func bybitOrderTypeFrom(odType string, price float64) string {
	odType = strings.ToLower(strings.TrimSpace(odType))
	switch odType {
	case banexg.OdTypeMarket, banexg.OdTypeStopMarket, banexg.OdTypeTakeProfitMarket, banexg.OdTypeTrailingStopMarket:
		return "Market"
	case banexg.OdTypeLimit, banexg.OdTypeStopLimit, banexg.OdTypeTakeProfitLimit:
		return "Limit"
	default:
		if price > 0 {
			return "Limit"
		}
		return "Market"
	}
}

func isBybitStopOrderType(odType string) bool {
	switch strings.ToLower(strings.TrimSpace(odType)) {
	case banexg.OdTypeStopLimit, banexg.OdTypeStopMarket, banexg.OdTypeTakeProfitLimit, banexg.OdTypeTakeProfitMarket:
		return true
	default:
		return false
	}
}

func parseBybitOrderType(orderType, stopOrderType string, triggerPrice float64) string {
	baseType := strings.ToLower(strings.TrimSpace(orderType))
	stopType := strings.TrimSpace(stopOrderType)
	switch stopType {
	case "TakeProfit", "PartialTakeProfit":
		if baseType == "market" {
			return banexg.OdTypeTakeProfitMarket
		}
		if baseType == "limit" {
			return banexg.OdTypeTakeProfitLimit
		}
		return banexg.OdTypeTakeProfitMarket
	case "StopLoss", "PartialStopLoss":
		if baseType == "limit" {
			return banexg.OdTypeStopLimit
		}
		return banexg.OdTypeStopMarket
	case "TrailingStop":
		return banexg.OdTypeTrailingStopMarket
	case "Stop":
		if baseType == "market" {
			return banexg.OdTypeStopMarket
		}
		return banexg.OdTypeStopLimit
	}
	if triggerPrice > 0 {
		if baseType == "market" {
			return banexg.OdTypeStopMarket
		}
		if baseType == "limit" {
			return banexg.OdTypeStopLimit
		}
	}
	return baseType
}

func parseBybitOrderStatus(status string) string {
	switch strings.TrimSpace(status) {
	case "New", "Untriggered", "Triggered", "Created", "PendingCancel", "Active":
		return banexg.OdStatusOpen
	case "PartiallyFilled":
		return banexg.OdStatusPartFilled
	case "Filled":
		return banexg.OdStatusFilled
	case "Cancelled", "PartiallyFilledCanceled", "Deactivated":
		return banexg.OdStatusCanceled
	case "Rejected":
		return banexg.OdStatusRejected
	default:
		return status
	}
}

// bybitExecStateFromQty derives order state from order and remaining quantities.
// Bybit execution stream does not carry order status, so we infer it here.
func bybitExecStateFromQty(orderQty, leavesQty, execQty float64) string {
	if orderQty > 0 {
		filled := orderQty - leavesQty
		if filled <= 0 {
			return banexg.OdStatusOpen
		}
		if leavesQty <= 0 || filled >= orderQty {
			return banexg.OdStatusFilled
		}
		return banexg.OdStatusPartFilled
	}
	if execQty > 0 {
		return banexg.OdStatusPartFilled
	}
	return banexg.OdStatusOpen
}

func parseBybitOrderFee(e *Bybit, info map[string]interface{}) *banexg.Fee {
	if info == nil {
		return nil
	}
	if raw, ok := info["cumFeeDetail"]; ok {
		if data, ok := raw.(map[string]interface{}); ok {
			for currency, val := range data {
				cost := parseBybitNum(val)
				if cost == 0 {
					continue
				}
				currency = bybitSafeCurrency(e, currency)
				return &banexg.Fee{Currency: currency, Cost: cost}
			}
		}
	}
	if raw, ok := info["cumExecFee"]; ok {
		cost := parseBybitNum(raw)
		if cost == 0 {
			return nil
		}
		currency := ""
		if feeCcy, ok := info["feeCurrency"].(string); ok {
			currency = bybitSafeCurrency(e, feeCcy)
		}
		return &banexg.Fee{Currency: currency, Cost: cost}
	}
	return nil
}

func setBybitPriceArg(e *Bybit, market *banexg.Market, args map[string]interface{}, key string, val float64, allowZero bool) *errs.Error {
	if val == 0 {
		if allowZero {
			args[key] = "0"
		}
		return nil
	}
	if val < 0 {
		return nil
	}
	prec, err := e.PrecPrice(market, val)
	if err != nil {
		return err
	}
	args[key] = strconv.FormatFloat(prec, 'f', -1, 64)
	return nil
}

type bybitPriceArg struct {
	key string
	val float64
}

func setBybitPriceArgs(e *Bybit, market *banexg.Market, args map[string]interface{}, allowZero bool, items ...bybitPriceArg) *errs.Error {
	for _, item := range items {
		if err := setBybitPriceArg(e, market, args, item.key, item.val, allowZero); err != nil {
			return err
		}
	}
	return nil
}

func popBybitFloatArg(args map[string]interface{}, key string) (float64, bool) {
	raw, ok := args[key]
	if !ok {
		return 0, false
	}
	val, err := utils.ParseNum(raw)
	if err != nil {
		return 0, false
	}
	delete(args, key)
	return val, true
}

func setBybitFloatArg(args map[string]interface{}, key string, val float64, allowZero bool) {
	if val == 0 {
		if allowZero {
			args[key] = "0"
		}
		return
	}
	if val < 0 {
		return
	}
	args[key] = strconv.FormatFloat(val, 'f', -1, 64)
}

func popAndSetBybitFloatArgs(args map[string]interface{}, allowZero bool, keys ...string) {
	for _, key := range keys {
		if val, ok := popBybitFloatArg(args, key); ok {
			setBybitFloatArg(args, key, val, allowZero)
		}
	}
}

type bybitPriceParam struct {
	param string
	key   string
}

func popAndSetBybitPriceArgs(e *Bybit, market *banexg.Market, args map[string]interface{}, allowZero bool, items ...bybitPriceParam) *errs.Error {
	for _, item := range items {
		if val, ok := popBybitFloatArg(args, item.param); ok {
			if err := setBybitPriceArg(e, market, args, item.key, val, allowZero); err != nil {
				return err
			}
		}
	}
	return nil
}

func applyBybitSmpType(args map[string]interface{}) {
	if val, ok := args[banexg.ParamSelfTradePrevention]; ok {
		if _, exists := args["smpType"]; !exists {
			args["smpType"] = val
		}
		delete(args, banexg.ParamSelfTradePrevention)
	}
}

func hasAnyBybitArgs(args map[string]interface{}, keys ...string) bool {
	if len(args) == 0 {
		return false
	}
	for _, key := range keys {
		if _, ok := args[key]; ok {
			return true
		}
	}
	return false
}

var bybitTpslKeys = []string{
	"takeProfit",
	"stopLoss",
	"tpLimitPrice",
	"slLimitPrice",
	"tpOrderType",
	"slOrderType",
}

const bybitHistoryWindowMS = int64(7 * 24 * 60 * 60 * 1000)

func validateBybitTimeWindow(args map[string]interface{}) *errs.Error {
	start := parseBybitInt(args["startTime"])
	end := parseBybitInt(args["endTime"])
	if start > 0 && end > 0 && end-start > bybitHistoryWindowMS {
		return errs.NewMsg(errs.CodeParamInvalid, "time range must be within 7 days")
	}
	return nil
}

func normalizeBybitLoopIntv(loopIntv int64, autoClip bool) (int64, *errs.Error) {
	if loopIntv <= 0 {
		return 0, nil
	}
	if loopIntv > bybitHistoryWindowMS {
		if autoClip {
			return bybitHistoryWindowMS, nil
		}
		return 0, errs.NewMsg(errs.CodeParamInvalid, "loopIntv must be within 7 days for bybit (or enable autoClip)")
	}
	return loopIntv, nil
}

func setBybitTimeRangeArgs(args map[string]interface{}, start, end int64) {
	if start > 0 {
		args["startTime"] = start
	} else {
		delete(args, "startTime")
	}
	if end > 0 {
		args["endTime"] = end
	} else {
		delete(args, "endTime")
	}
}

func clearBybitPagingArgs(args map[string]interface{}) {
	// fetchV5List uses and may leave paging cursor/limit in args.
	delete(args, "cursor")
}

func bybitLoopTimeRange(since, until, loopIntv int64, direction string, nowMS int64, cb func(start, end int64) (bool, *errs.Error)) *errs.Error {
	if loopIntv <= 0 {
		return errs.NewMsg(errs.CodeParamInvalid, "loopIntv is required")
	}
	if until <= 0 {
		until = nowMS
	}
	endToStart := (direction == "" && since == 0) || direction == "endToStart"
	if endToStart {
		curEnd := until
		for {
			curStart := max(since, curEnd-loopIntv)
			stop, err := cb(curStart, curEnd)
			if err != nil || stop {
				return err
			}
			if curStart <= since {
				return nil
			}
			curEnd = curStart
			if curEnd <= 0 {
				return nil
			}
		}
	}
	if since <= 0 {
		return errs.NewMsg(errs.CodeParamInvalid, "since is required for startToEnd")
	}
	curStart := since
	for {
		curEnd := min(until, curStart+loopIntv)
		stop, err := cb(curStart, curEnd)
		if err != nil || stop {
			return err
		}
		if curEnd >= until {
			return nil
		}
		curStart = curEnd
	}
}

func validateBybitOrderExtraArgs(market *banexg.Market, orderType string, args map[string]interface{}) *errs.Error {
	if market == nil {
		return nil
	}
	isContract := market.Linear || market.Inverse
	if err := rejectBybitArgs(args, market.Spot, "orderFilter only supports spot market", "orderFilter"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "triggerDirection only supports linear/inverse market", "triggerDirection"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "triggerBy only supports linear/inverse market", "triggerBy"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "tpTriggerBy only supports linear/inverse market", "tpTriggerBy"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "slTriggerBy only supports linear/inverse market", "slTriggerBy"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "tpslMode only supports linear/inverse market", "tpslMode"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, !market.Option, "tp/sl order params are not supported for option", "tpOrderType", "slOrderType", "tpLimitPrice", "slLimitPrice"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "bboSideType only supports linear/inverse market", "bboSideType"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "bboLevel only supports linear/inverse market", "bboLevel"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, isContract, "closeOnTrigger only supports linear/inverse market", "closeOnTrigger"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, market.Option, "mmp only supports option market", "mmp"); err != nil {
		return err
	}
	if err := rejectBybitArgs(args, market.Option, "orderIv only supports option market", "orderIv"); err != nil {
		return err
	}
	if orderType != "" && orderType != "Market" {
		if err := rejectBybitArgs(args, false, "slippageTolerance only supports market order", "slippageTolerance"); err != nil {
			return err
		}
		if err := rejectBybitArgs(args, false, "slippageToleranceType only supports market order", "slippageToleranceType"); err != nil {
			return err
		}
	}
	return nil
}

func rejectBybitArgs(args map[string]interface{}, allow bool, msg string, keys ...string) *errs.Error {
	if allow {
		return nil
	}
	for _, key := range keys {
		if _, ok := args[key]; ok {
			return errs.NewMsg(errs.CodeParamInvalid, msg)
		}
	}
	return nil
}

func rejectBybitBefore(args map[string]interface{}) *errs.Error {
	if _, ok := args[banexg.ParamBefore]; ok {
		delete(args, banexg.ParamBefore)
		return errs.NewMsg(errs.CodeNotSupport, "bybit does not support before cursor")
	}
	return nil
}

func parseBybitOrder(e *Bybit, item *OrderInfo, info map[string]interface{}, marketType string) *banexg.Order {
	if item == nil {
		return nil
	}
	symbol := e.SymbolByID(item.Symbol, marketType)
	price := parseBybitNum(item.Price)
	amount := parseBybitNum(item.Qty)
	filled := parseBybitNum(item.CumExecQty)
	remaining := parseBybitNum(item.LeavesQty)
	if remaining == 0 && amount > 0 {
		remaining = amount - filled
		if remaining < 0 {
			remaining = 0
		}
	}
	avgPrice := parseBybitNum(item.AvgPrice)
	cost := parseBybitNum(item.CumExecValue)
	if cost == 0 && avgPrice > 0 && filled > 0 {
		cost = avgPrice * filled
	}
	market := e.MarketByID(item.Symbol, marketType)
	if market != nil && market.Inverse {
		// cumExecValue is in coin: price = contracts / coin; Cost is the quote face value
		if avgPrice == 0 && cost > 0 {
			avgPrice = filled / cost
		}
		cost = banexg.FillCost(market, filled, avgPrice)
	} else if avgPrice == 0 && cost > 0 && filled > 0 {
		avgPrice = cost / filled
	}
	triggerPrice := parseBybitNum(item.TriggerPrice)
	takeProfit := parseBybitNum(item.TakeProfit)
	stopLoss := parseBybitNum(item.StopLoss)
	stopPrice := triggerPrice
	timestamp := parseBybitInt(item.CreatedTime)
	lastUpdate := parseBybitInt(item.UpdatedTime)
	if timestamp == 0 {
		timestamp = lastUpdate
	}
	if lastUpdate == 0 {
		lastUpdate = timestamp
	}
	posSide := ""
	switch item.PositionIdx {
	case 1:
		posSide = banexg.PosSideLong
	case 2:
		posSide = banexg.PosSideShort
	default:
		if banexg.IsContract(marketType) || marketType == banexg.MarketOption {
			posSide = banexg.PosSideBoth // positionIdx 0: one-way mode
		}
	}
	tif := parseBybitTimeInForce(item.TimeInForce)
	orderType := parseBybitOrderType(item.OrderType, item.StopOrderType, triggerPrice)
	postOnly := strings.EqualFold(item.TimeInForce, "PostOnly") || tif == banexg.TimeInForcePO
	fee := parseBybitOrderFee(e, info)
	lastTrade := int64(0)
	if filled > 0 {
		lastTrade = lastUpdate
	}
	return &banexg.Order{
		Info:                banexg.InfoOf(info),
		ID:                  item.OrderId,
		ClientOrderID:       item.OrderLinkId,
		Timestamp:           timestamp,
		LastTradeTimestamp:  lastTrade,
		LastUpdateTimestamp: lastUpdate,
		Status:              parseBybitOrderStatus(item.OrderStatus),
		Symbol:              symbol,
		Type:                orderType,
		TimeInForce:         tif,
		PositionSide:        posSide,
		Side:                strings.ToLower(item.Side),
		Price:               price,
		Average:             avgPrice,
		Amount:              amount,
		Filled:              filled,
		Remaining:           remaining,
		TriggerPrice:        triggerPrice,
		StopPrice:           stopPrice,
		TakeProfitPrice:     takeProfit,
		StopLossPrice:       stopLoss,
		Cost:                cost,
		PostOnly:            postOnly,
		ReduceOnly:          item.ReduceOnly,
		Fee:                 fee,
	}
}

func parseBybitOrders(e *Bybit, items []map[string]interface{}, marketType string, symbol string) ([]*banexg.Order, *errs.Error) {
	arr, err := decodeBybitList[OrderInfo](items)
	if err != nil {
		return nil, err
	}
	result := make([]*banexg.Order, 0, len(arr))
	for i, item := range arr {
		order := parseBybitOrder(e, &item, items[i], marketType)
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

func isBybitMyTradeExecType(execType string) bool {
	switch execType {
	case "Trade", "AdlTrade", "BustTrade", "Delivery", "Settle", "BlockTrade", "MovePosition", "FutureSpread":
		return true
	default:
		return false
	}
}

func parseBybitMyTrade(e *Bybit, item *ExecutionInfo, info map[string]interface{}, marketType string) *banexg.MyTrade {
	if item == nil || !isBybitMyTradeExecType(item.ExecType) {
		return nil
	}
	symbol := e.SymbolByID(item.Symbol, marketType)
	price := parseBybitNum(item.ExecPrice)
	amount := parseBybitNum(item.ExecQty)
	market := e.MarketByID(item.Symbol, marketType)
	cost := parseBybitNum(item.ExecValue)
	if cost == 0 || market != nil && market.Inverse { // execValue is in coin for inverse
		cost = banexg.FillCost(market, amount, price)
	}
	feeCost := parseBybitNum(item.ExecFee)
	feeRate := parseBybitNum(item.FeeRate)
	feeCcy := bybitSafeCurrency(e, item.FeeCurrency)
	var fee *banexg.Fee
	if feeCost != 0 {
		fee = &banexg.Fee{Currency: feeCcy, Cost: feeCost, Rate: feeRate, IsMaker: item.IsMaker}
	}
	orderQty := parseBybitNum(item.OrderQty)
	leavesQty := parseBybitNum(item.LeavesQty)
	filled := 0.0
	if orderQty > 0 {
		filled = orderQty - leavesQty
		if filled < 0 {
			filled = 0
		}
	}
	state := bybitExecStateFromQty(orderQty, leavesQty, amount)
	trade := banexg.Trade{
		ID:        item.ExecId,
		Symbol:    symbol,
		Side:      strings.ToLower(item.Side),
		Type:      parseBybitOrderType(item.OrderType, item.StopOrderType, 0),
		Amount:    amount,
		Price:     price,
		Cost:      cost,
		Order:     item.OrderId,
		Timestamp: parseBybitInt(item.ExecTime),
		Maker:     item.IsMaker,
		Fee:       fee,
		Info:      banexg.InfoOf(info),
	}
	return &banexg.MyTrade{
		Trade:    trade,
		Filled:   filled,
		ClientID: item.OrderLinkId,
		Average:  price,
		State:    state,
		Info:     banexg.InfoOf(info),
	}
}

func parseBybitMyTrades(e *Bybit, items []map[string]interface{}, marketType string, symbol string) ([]*banexg.MyTrade, *errs.Error) {
	arr, err := decodeBybitList[ExecutionInfo](items)
	if err != nil {
		return nil, err
	}
	result := make([]*banexg.MyTrade, 0, len(arr))
	for i, item := range arr {
		trade := parseBybitMyTrade(e, &item, items[i], marketType)
		if trade == nil {
			continue
		}
		if symbol != "" && trade.Symbol != symbol {
			continue
		}
		result = append(result, trade)
	}
	return result, nil
}

func parseBybitIncome(e *Bybit, item *TransLogInfo, info map[string]interface{}, marketType string) *banexg.Income {
	if item == nil {
		return nil
	}
	symbol := e.SymbolByID(item.Symbol, marketType)
	income := parseBybitNum(item.Change)
	if income == 0 {
		cashFlow := parseBybitNum(item.CashFlow)
		funding := parseBybitNum(item.Funding)
		fee := parseBybitNum(item.Fee)
		income = cashFlow + funding - fee
	}
	asset := bybitSafeCurrency(e, item.Currency)
	return &banexg.Income{
		Symbol:     symbol,
		IncomeType: item.Type,
		Income:     income,
		Asset:      asset,
		Info:       item.Type,
		Time:       parseBybitInt(item.TransactionTime),
		TranID:     item.ID,
		TradeID:    item.TradeId,
	}
}

func (e *Bybit) loadBybitOrderArgs(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, string, string, *errs.Error) {
	args := utils.SafeParams(params)
	if symbol != "" {
		var market *banexg.Market
		var err *errs.Error
		args, market, err = e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, nil, "", "", err
		}
		category, err := bybitCategoryFromMarket(market)
		if err != nil {
			return nil, nil, "", "", err
		}
		args["category"] = category
		args["symbol"] = market.ID
		return args, market, market.Type, category, nil
	}
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, nil, "", "", err
	}
	category, err := bybitCategoryFromType(marketType)
	if err != nil {
		return nil, nil, "", "", err
	}
	args["category"] = category
	return args, nil, marketType, category, nil
}

func setBybitOrderID(args map[string]interface{}, orderId string) *errs.Error {
	clientOrderId := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if orderId != "" {
		args["orderId"] = orderId
		return nil
	}
	if clientOrderId != "" {
		args["orderLinkId"] = clientOrderId
		return nil
	}
	return errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
}

func applyBybitClientOrderID(args map[string]interface{}) {
	if val, ok := args[banexg.ParamClientOrderId]; ok {
		if _, exists := args["orderLinkId"]; !exists {
			args["orderLinkId"] = val
		}
		delete(args, banexg.ParamClientOrderId)
	}
}

func applyBybitTimeRange(args map[string]interface{}, since int64) {
	if since > 0 {
		args["startTime"] = since
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["endTime"] = until
	}
}

func (e *Bybit) createBybitTradingStop(symbol, side string, amount, price float64, market *banexg.Market, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	if market == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	if !(market.Linear || market.Inverse) {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "trailing stop only supports linear/inverse market")
	}
	// a trading stop only reduces the position, so reduceOnly/closePosition are implied; it has no client id
	o, err := e.ParseOrderOpts(args, market, banexg.OrdTrailing|banexg.OrdPosSide|banexg.OrdReduceOnly|banexg.OrdClientID|banexg.OrdClosePosition)
	if err != nil {
		return nil, err
	}
	if o.PositionSide != "" {
		args[banexg.ParamPositionSide] = o.PositionSide
	}
	if err := ensureBybitPositionIdx(args); err != nil {
		return nil, err
	}
	if tpslMode := utils.GetMapVal(args, "tpslMode", ""); tpslMode == "" {
		args["tpslMode"] = "Full"
	}
	trailingDistance, activationPrice := o.TrailingDistance, o.ActivationPrice
	if o.CallbackRate != 0 || o.TrailingStep != 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "callbackRate/trailingStep not supported for bybit trailing stop")
	}
	if trailingDistance > 0 {
		args["trailingStop"] = trailingDistance
	}
	if activationPrice > 0 {
		args["activePrice"] = activationPrice
	}
	if err := popAndSetBybitPriceArgs(e, market, args, false,
		bybitPriceParam{param: "trailingStop", key: "trailingStop"},
		bybitPriceParam{param: "activePrice", key: "activePrice"},
	); err != nil {
		return nil, err
	}
	if _, ok := args["trailingStop"]; !ok {
		return nil, errs.NewMsg(errs.CodeParamRequired, "trailingDistance required for bybit trailing stop")
	}
	tryNum := e.GetRetryNum("SetTradingStop", 0)
	res := requestRetry[map[string]interface{}](e, MethodPrivatePostV5PositionTradingStop, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	return &banexg.Order{
		ID:        "",
		Symbol:    symbol,
		Type:      banexg.OdTypeTrailingStopMarket,
		Side:      side,
		Amount:    amount,
		Price:     price,
		Status:    banexg.OdStatusOpen,
		Timestamp: e.MilliSeconds(),
		Info:      banexg.InfoOf(res.Result),
	}, nil
}

// Standard CreateOrder options: spot sizes market buys by cost, derivatives hold positions.
const (
	bybitOrderOpts = banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdTrigger | banexg.OrdSLTP | banexg.OrdTriggerDir | banexg.OrdClosePosition
	bybitSpotOpts  = bybitOrderOpts | banexg.OrdCost
	bybitDerivOpts = bybitOrderOpts | banexg.OrdReduceOnly | banexg.OrdPosSide
)

var bybitTriggerBy = map[string]string{banexg.TriggerByLast: "LastPrice", banexg.TriggerByMark: "MarkPrice", banexg.TriggerByIndex: "IndexPrice"}

func (e *Bybit) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, _, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if market == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	if err = banexg.RejectRenamed(args, "trailingDelta", banexg.ParamTrailingDistance,
		"selfTradePreventionMode", banexg.ParamSelfTradePrevention); err != nil {
		return nil, err
	}
	hasTrailing := hasAnyBybitArgs(args,
		banexg.ParamTrailingDistance,
		banexg.ParamActivationPrice,
		banexg.ParamCallbackRate,
		"trailingStop",
		"activePrice",
	)
	if hasTrailing {
		if odType != banexg.OdTypeTrailingStopMarket {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "trailing stop params only supported for trailing stop orders")
		}
		send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
		return e.createBybitTradingStop(symbol, side, amount, price, market, args)
	}
	if odType == banexg.OdTypeTrailingStopMarket {
		send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
		return e.createBybitTradingStop(symbol, side, amount, price, market, args)
	}
	if odType != banexg.OdTypeMarket && odType != banexg.OdTypeLimit && !isBybitStopOrderType(odType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "bybit does not support order type %s", odType)
	}
	applyBybitClientOrderID(args)
	applyBybitSmpType(args)
	triggerBy, err := banexg.PopTriggerBy(args, bybitTriggerBy)
	if err != nil {
		return nil, err
	}
	supported := banexg.OrderOpt(bybitSpotOpts)
	if market.Contract {
		supported = bybitDerivOpts
	}
	o, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	if triggerBy != "" {
		args["triggerBy"] = triggerBy
	}
	if o.TriggerDirection != "" { // 1: fires when the price rises, 2: when it falls
		args["triggerDirection"] = map[string]int{banexg.TriggerUp: 1, banexg.TriggerDown: 2}[o.TriggerDirection]
	}
	if o.PositionSide != "" {
		args[banexg.ParamPositionSide] = o.PositionSide
	}
	closePosition, reduceOnly := o.ClosePosition, o.ReduceOnly
	if closePosition {
		if !(market.Linear || market.Inverse) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "closePosition only valid for linear/inverse markets")
		}
		if _, ok := args["closeOnTrigger"]; !ok {
			args["closeOnTrigger"] = true
		}
		reduceOnly = true
	}
	if reduceOnly {
		args["reduceOnly"] = true
	}
	forceClose := closePosition
	bySide, err := bybitSide(side)
	if err != nil {
		return nil, err
	}
	args["side"] = bySide
	side = strings.ToLower(bySide) // the trigger directions below compare it
	if market.Option {
		orderLinkId := utils.GetMapVal(args, "orderLinkId", "")
		if strings.TrimSpace(orderLinkId) == "" {
			return nil, errs.NewMsg(errs.CodeParamRequired, "orderLinkId required for option orders")
		}
	}
	autoPositionIdx := false
	if market.Contract {
		_, explicitPositionIdx := args["positionIdx"]
		if err := ensureBybitPositionIdx(args); err != nil {
			return nil, err
		}
		autoPositionIdx = !explicitPositionIdx && args["positionIdx"] != 0
	}
	// selling the long or buying the short side of a hedged position reduces it, with or without reduceOnly
	closing := reduceOnly || o.PositionSide == banexg.PosSideLong && side == banexg.OdSideSell ||
		o.PositionSide == banexg.PosSideShort && side == banexg.OdSideBuy
	orderType := bybitOrderTypeFrom(odType, price)
	args["orderType"] = orderType
	if orderType == "Limit" && price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price required for limit order")
	}
	if err := validateBybitOrderExtraArgs(market, orderType, args); err != nil {
		return nil, err
	}
	tif, postOnly := o.TimeInForce, o.PostOnly
	if postOnly && orderType == "Market" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly not allowed for market order")
	}
	if postOnly {
		tif = "PostOnly"
	}
	if tif != "" {
		args["timeInForce"] = normalizeBybitTimeInForce(tif)
	}
	triggerPrice, attachedStopLoss, attachedTakeProfit := o.TriggerPrice, o.StopLossPrice, o.TakeProfitPrice
	isStopOdType := isBybitStopOrderType(odType)

	// Bybit documents triggerPrice for spot, linear and inverse only; an option order carrying it could execute at once
	if market.Option && (isStopOdType || triggerPrice > 0) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "bybit options have no conditional orders")
	}

	// Bybit creates conditional orders via triggerPrice (see Bybit V5 create-order docs).
	// In banexg, stop/tp order types represent conditional orders; for those, do NOT send attached TP/SL fields.
	if isStopOdType {
		if triggerPrice, _, err = o.OneTrigger(odType); err != nil {
			return nil, err
		}
		attachedStopLoss, attachedTakeProfit = 0, 0
	} else if closing && triggerPrice == 0 && market.Contract && !market.Option && (attachedStopLoss > 0) != (attachedTakeProfit > 0) {
		// A reducing order cannot carry TP/SL (they attach to an opening order): as on other venues, a single
		// stopLossPrice/takeProfitPrice on it makes the order itself conditional.
		// https://bybit-exchange.github.io/docs/v5/order/create-order (triggerPrice, triggerDirection, reduceOnly)
		if attachedTakeProfit > 0 {
			triggerPrice = attachedTakeProfit
			if _, ok := args["triggerDirection"]; !ok {
				args["triggerDirection"] = map[string]int{banexg.OdSideBuy: 2, banexg.OdSideSell: 1}[side]
			}
		} else {
			triggerPrice = attachedStopLoss // the default direction below is the stop one
		}
		attachedStopLoss, attachedTakeProfit = 0, 0
	}
	// For linear/inverse markets, set triggerDirection when triggerPrice is used
	if triggerPrice > 0 && (market.Linear || market.Inverse) {
		if _, ok := args["triggerDirection"]; !ok {
			od := strings.ToLower(strings.TrimSpace(odType))
			switch od {
			case banexg.OdTypeTakeProfitLimit, banexg.OdTypeTakeProfitMarket:
				// Take profit: Sell triggers when price rises, Buy triggers when price falls.
				if side == banexg.OdSideBuy {
					args["triggerDirection"] = 2
				} else {
					args["triggerDirection"] = 1
				}
			default:
				// Default stop/breakout behavior: Buy triggers when price rises, Sell triggers when price falls.
				if side == banexg.OdSideBuy {
					args["triggerDirection"] = 1
				} else {
					args["triggerDirection"] = 2
				}
			}
		}
	}
	if err := setBybitPriceArgs(e, market, args, false,
		bybitPriceArg{key: "triggerPrice", val: triggerPrice},
		bybitPriceArg{key: "takeProfit", val: attachedTakeProfit},
		bybitPriceArg{key: "stopLoss", val: attachedStopLoss},
	); err != nil {
		return nil, err
	}
	if err := popAndSetBybitPriceArgs(e, market, args, false,
		bybitPriceParam{param: "tpLimitPrice", key: "tpLimitPrice"},
		bybitPriceParam{param: "slLimitPrice", key: "slLimitPrice"},
	); err != nil {
		return nil, err
	}
	if market.Option {
		popAndSetBybitFloatArgs(args, true, "orderIv")
	}
	popAndSetBybitFloatArgs(args, false, "slippageTolerance")
	if closing && hasAnyBybitArgs(args, bybitTpslKeys...) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "reduceOnly cannot be used with takeProfit/stopLoss")
	}
	// Bybit documents attached TP/SL for spot limit orders only; a market order carrying them could fill unprotected
	// https://bybit-exchange.github.io/docs/v5/order/create-order (takeProfit, stopLoss)
	if (market.Spot || market.Type == banexg.MarketMargin) && orderType == "Market" && hasAnyBybitArgs(args, bybitTpslKeys...) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "bybit spot market orders take no attached takeProfit/stopLoss: use a limit order, or place the stop as its own conditional order")
	}
	if market.Spot && (isBybitStopOrderType(odType) || triggerPrice > 0) {
		if _, ok := args["orderFilter"]; !ok {
			args["orderFilter"] = "StopOrder"
		}
	}
	if market.Spot || market.Type == banexg.MarketMargin {
		if market.Type == banexg.MarketMargin || utils.PopMapVal(args, banexg.ParamMarginMode, "") != "" {
			args["isLeverage"] = 1
		}
	}
	if forceClose {
		args["qty"] = "0"
	} else if orderType == "Market" && market.Spot {
		cost := o.Cost
		if cost <= 0 && amount <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "amount or cost required for market order")
		}
		if cost > 0 {
			precCost, err := e.PrecCost(market, cost)
			if err != nil {
				return nil, err
			}
			args["qty"] = strconv.FormatFloat(precCost, 'f', -1, 64)
			if _, ok := args["marketUnit"]; !ok {
				args["marketUnit"] = "quoteCoin"
			}
		} else {
			precAmt, err := e.PrecAmount(market, amount)
			if err != nil {
				return nil, err
			}
			args["qty"] = strconv.FormatFloat(precAmt, 'f', -1, 64)
			if _, ok := args["marketUnit"]; !ok {
				args["marketUnit"] = "baseCoin"
			}
		}
	} else {
		if amount <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "amount is required")
		}
		precAmt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["qty"] = strconv.FormatFloat(precAmt, 'f', -1, 64)
	}
	if orderType == "Limit" && price > 0 {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = strconv.FormatFloat(precPrice, 'f', -1, 64)
	}
	tryNum := e.GetRetryNum("CreateOrder", 0)
	send.Mark(utils.GetMapVal(args, "orderLinkId", ""))
	res := requestRetry[OrderResult](e, MethodPrivatePostV5OrderCreate, args, tryNum)
	// a reduceOnly order naming the side it would open must not be re-sent without that side: it would reduce the other
	if bybitPositionModeMismatch(res.Error) && autoPositionIdx && banexg.CheckReduceSide(side, o) == nil {
		args["positionIdx"] = 0
		if closing {
			args["reduceOnly"] = true // one-way mode: without it the order could open the opposite position
		}
		res = requestRetry[OrderResult](e, MethodPrivatePostV5OrderCreate, args, tryNum)
	}
	if res.Error != nil {
		return nil, res.Error
	}
	return &banexg.Order{
		ID:            res.Result.OrderId,
		ClientOrderID: res.Result.OrderLinkId,
		Symbol:        symbol,
		Type:          odType,
		Side:          side,
		Amount:        amount,
		Price:         price,
		Status:        banexg.OdStatusOpen,
		Timestamp:     e.MilliSeconds(),
	}, nil
}

func (e *Bybit) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, _, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if market == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	if err := setBybitOrderID(args, orderId); err != nil {
		return nil, err
	}
	triggerBy, err := banexg.PopTriggerBy(args, bybitTriggerBy)
	if err != nil {
		return nil, err
	}
	// an explicit 0 removes a price here, so these are read below rather than as order options
	prices := map[string]interface{}{}
	for _, key := range []string{banexg.ParamTriggerPrice, banexg.ParamTakeProfitPrice, banexg.ParamStopLossPrice} {
		if v, ok := args[key]; ok {
			prices[key] = v
			delete(args, key)
		}
	}
	// positionSide is accepted and ignored
	if _, err = e.ParseOrderOpts(args, market, banexg.OrdPosSide); err != nil {
		return nil, err
	}
	maps.Copy(args, prices)
	if triggerBy != "" {
		args["triggerBy"] = triggerBy
	}
	if amount > 0 {
		precAmt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["qty"] = strconv.FormatFloat(precAmt, 'f', -1, 64)
	}
	if price > 0 {
		precPrice, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = strconv.FormatFloat(precPrice, 'f', -1, 64)
	}
	if err := popAndSetBybitPriceArgs(e, market, args, true,
		bybitPriceParam{param: banexg.ParamTriggerPrice, key: "triggerPrice"},
		bybitPriceParam{param: banexg.ParamTakeProfitPrice, key: "takeProfit"},
		bybitPriceParam{param: banexg.ParamStopLossPrice, key: "stopLoss"},
		bybitPriceParam{param: "tpLimitPrice", key: "tpLimitPrice"},
		bybitPriceParam{param: "slLimitPrice", key: "slLimitPrice"},
	); err != nil {
		return nil, err
	}
	if err := validateBybitOrderExtraArgs(market, "", args); err != nil {
		return nil, err
	}
	if market.Option {
		popAndSetBybitFloatArgs(args, true, "orderIv")
	}
	tryNum := e.GetRetryNum("EditOrder", 0)
	res := requestRetry[OrderResult](e, MethodPrivatePostV5OrderAmend, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	return &banexg.Order{
		ID:            res.Result.OrderId,
		ClientOrderID: res.Result.OrderLinkId,
		Symbol:        symbol,
		Side:          side,
		Amount:        amount,
		Price:         price,
		Status:        banexg.OdStatusOpen,
		Timestamp:     e.MilliSeconds(),
	}, nil
}

func (e *Bybit) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, _, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if market == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	if err := setBybitOrderID(args, id); err != nil {
		return nil, err
	}
	tryNum := e.GetRetryNum("CancelOrder", 0)
	res := requestRetry[OrderResult](e, MethodPrivatePostV5OrderCancel, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	return &banexg.Order{
		ID:            res.Result.OrderId,
		ClientOrderID: res.Result.OrderLinkId,
		Symbol:        symbol,
		Status:        banexg.OdStatusCanceled,
		Timestamp:     e.MilliSeconds(),
	}, nil
}

func (e *Bybit) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, marketType, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if market == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if err := setBybitOrderID(args, id); err != nil {
		return nil, err
	}
	tryNum := e.GetRetryNum("FetchOrder", 1)
	res := requestRetry[V5ListResult](e, MethodPrivateGetV5OrderRealtime, args, tryNum)
	if res.Error != nil {
		return nil, res.Error
	}
	orders, err := parseBybitOrders(e, res.Result.List, marketType, symbol)
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		hisArgs := utils.SafeParams(args)
		delete(hisArgs, "openOnly")
		hisRes := requestRetry[V5ListResult](e, MethodPrivateGetV5OrderHistory, hisArgs, tryNum)
		if hisRes.Error != nil {
			return nil, hisRes.Error
		}
		orders, err = parseBybitOrders(e, hisRes.Result.List, marketType, symbol)
		if err != nil {
			return nil, err
		}
		if len(orders) == 0 {
			return nil, errs.NewMsg(errs.CodeDataNotFound, "empty order result")
		}
	}
	return orders[0], nil
}

func (e *Bybit) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, _, marketType, category, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if err := rejectBybitBefore(args); err != nil {
		return nil, err
	}
	fullSnapshot := utils.PopMapVal(args, banexg.ParamFullSnapshot, false)
	utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	applyBybitClientOrderID(args)
	settleCoins := utils.PopMapVal(args, banexg.ParamSettleCoins, []string(nil))
	if category == banexg.MarketSpot {
		settleCoins = nil
	}
	if len(settleCoins) > 1 {
		var result []*banexg.Order
		for _, coin := range settleCoins {
			reqArgs := utils.SafeParams(args)
			reqArgs["settleCoin"] = coin
			orders, err := e.fetchOpenOrdersOnce(symbol, marketType, limit, reqArgs, fullSnapshot)
			if err != nil {
				return nil, err
			}
			result = mergeBybitOrders(result, orders)
		}
		if result == nil {
			result = []*banexg.Order{}
		}
		if fullSnapshot && limit > 0 && len(result) > limit {
			return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot exceeds limit: %d", limit)
		}
		return result, nil
	}
	if len(settleCoins) == 1 {
		if _, ok := args["settleCoin"]; !ok {
			args["settleCoin"] = settleCoins[0]
		}
	}
	if symbol == "" && category == banexg.MarketLinear {
		if _, ok := args["symbol"]; !ok {
			if _, ok2 := args["settleCoin"]; !ok2 {
				if _, ok3 := args["baseCoin"]; !ok3 {
					return nil, errs.NewMsg(errs.CodeParamRequired, "linear open orders require symbol, baseCoin or settleCoin")
				}
			}
		}
	}
	orders, err := e.fetchOpenOrdersOnce(symbol, marketType, limit, args, fullSnapshot)
	if err != nil || category != banexg.MarketSpot {
		return orders, err
	}
	if _, ok := args["orderFilter"]; ok {
		return orders, nil
	}
	// Spot conditional orders are only reliably listed with orderFilter=StopOrder.
	stopArgs := utils.SafeParams(args)
	stopArgs["orderFilter"] = "StopOrder"
	stopOrders, err := e.fetchOpenOrdersOnce(symbol, marketType, limit, stopArgs, fullSnapshot)
	if err != nil {
		return nil, err
	}
	result := mergeBybitOrders(orders, stopOrders)
	if fullSnapshot && limit > 0 && len(result) > limit {
		return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot exceeds limit: %d", limit)
	}
	return result, nil
}

// mergeBybitOrders appends orders from extra that are not already in base (by symbol and order/client ID).
func mergeBybitOrders(base, extra []*banexg.Order) []*banexg.Order {
	seen := make(map[string]struct{}, len(base)+len(extra))
	key := func(od *banexg.Order) string {
		id := od.ID
		if id == "" {
			id = od.ClientOrderID
		}
		if id == "" {
			return od.Symbol
		}
		return od.Symbol + ":" + id
	}
	for _, od := range base {
		seen[key(od)] = struct{}{}
	}
	for _, od := range extra {
		if _, ok := seen[key(od)]; ok {
			continue
		}
		seen[key(od)] = struct{}{}
		base = append(base, od)
	}
	return base
}

func (e *Bybit) fetchOpenOrdersOnce(symbol, marketType string, limit int, args map[string]interface{}, fullSnapshot bool) ([]*banexg.Order, *errs.Error) {
	tryNum := e.GetRetryNum("FetchOpenOrders", 1)
	var items []map[string]interface{}
	var err *errs.Error
	if fullSnapshot {
		items, err = fetchV5ListComplete(e, MethodPrivateGetV5OrderRealtime, args, tryNum, limit, 50)
	} else {
		items, err = fetchV5List(e, MethodPrivateGetV5OrderRealtime, args, tryNum, limit, 50)
	}
	if err != nil {
		return nil, err
	}
	orders, err := parseBybitOrders(e, items, marketType, symbol)
	if err != nil {
		return nil, err
	}
	if fullSnapshot {
		if len(orders) != len(items) {
			return nil, errs.NewMsg(errs.CodeUnmarshalFail, "incomplete open order parse: got %d of %d", len(orders), len(items))
		}
		seen := make(map[string]struct{}, len(orders))
		for _, order := range orders {
			if order == nil || order.ID == "" {
				return nil, errs.NewMsg(errs.CodeUnmarshalFail, "open order has no order ID")
			}
			if _, ok := seen[order.ID]; ok {
				return nil, errs.NewMsg(errs.CodeRunTime, "duplicate open order in snapshot: %s", order.ID)
			}
			seen[order.ID] = struct{}{}
		}
	}
	return orders, nil
}

func (e *Bybit) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, _, marketType, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if err := rejectBybitBefore(args); err != nil {
		return nil, err
	}
	applyBybitClientOrderID(args)
	tryNum := e.GetRetryNum("FetchOrders", 1)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	loopIntv := utils.PopMapVal(args, banexg.ParamLoopIntv, int64(0))
	direction := utils.PopMapVal(args, banexg.ParamDirection, "")
	autoClip := utils.PopMapVal(args, ParamAutoClip, false)
	loopIntv, err2 := normalizeBybitLoopIntv(loopIntv, autoClip)
	if err2 != nil {
		return nil, err2
	}

	needLoop := loopIntv > 0
	if !needLoop {
		// Single request first; if it violates Bybit's 7-day constraint and autoClip is enabled, fall back to windowed fetch.
		setBybitTimeRangeArgs(args, since, until)
		if err := validateBybitTimeWindow(args); err != nil {
			if !(autoClip && since > 0 && until > 0) {
				return nil, err
			}
			needLoop = true
			loopIntv = bybitHistoryWindowMS
		}
	}
	if !needLoop {
		items, err := fetchV5List(e, MethodPrivateGetV5OrderHistory, args, tryNum, limit, 50)
		if err != nil {
			return nil, err
		}
		return parseBybitOrders(e, items, marketType, symbol)
	}

	nowMS := e.MilliSeconds()
	if until <= 0 {
		until = nowMS
	}
	if loopIntv > bybitHistoryWindowMS {
		// Should never happen due to normalizeBybitLoopIntv, but keep a hard guard here.
		loopIntv = bybitHistoryWindowMS
	}
	result := make([]*banexg.Order, 0)
	seen := make(map[string]struct{})
	loopErr := bybitLoopTimeRange(since, until, loopIntv, direction, nowMS, func(start, end int64) (bool, *errs.Error) {
		clearBybitPagingArgs(args)
		setBybitTimeRangeArgs(args, start, end)
		if err := validateBybitTimeWindow(args); err != nil {
			return true, err
		}
		remLimit := limit
		if limit > 0 {
			remLimit = limit - len(result)
			if remLimit <= 0 {
				return true, nil
			}
		}
		items, err := fetchV5List(e, MethodPrivateGetV5OrderHistory, args, tryNum, remLimit, 50)
		if err != nil {
			return true, err
		}
		orders, err := parseBybitOrders(e, items, marketType, symbol)
		if err != nil {
			return true, err
		}
		for _, od := range orders {
			if od == nil {
				continue
			}
			key := od.ID
			if key == "" {
				if od.ClientOrderID != "" {
					key = od.Symbol + ":" + od.ClientOrderID
				} else {
					key = od.Symbol + ":" + strconv.FormatInt(od.Timestamp, 10)
				}
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			result = append(result, od)
			if limit > 0 && len(result) >= limit {
				return true, nil
			}
		}
		return false, nil
	})
	if loopErr != nil {
		return result, loopErr
	}
	return result, nil
}

func (e *Bybit) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, _, marketType, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if err := rejectBybitBefore(args); err != nil {
		return nil, err
	}
	applyBybitClientOrderID(args)
	tryNum := e.GetRetryNum(banexg.ApiFetchMyTrades, 1)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	loopIntv := utils.PopMapVal(args, banexg.ParamLoopIntv, int64(0))
	direction := utils.PopMapVal(args, banexg.ParamDirection, "")
	autoClip := utils.PopMapVal(args, ParamAutoClip, false)
	loopIntv, err2 := normalizeBybitLoopIntv(loopIntv, autoClip)
	if err2 != nil {
		return nil, err2
	}

	needLoop := loopIntv > 0
	if !needLoop {
		setBybitTimeRangeArgs(args, since, until)
		if err := validateBybitTimeWindow(args); err != nil {
			if !(autoClip && since > 0 && until > 0) {
				return nil, err
			}
			needLoop = true
			loopIntv = bybitHistoryWindowMS
		}
	}
	if !needLoop {
		items, err := fetchV5List(e, MethodPrivateGetV5ExecutionList, args, tryNum, limit, 100)
		if err != nil {
			return nil, err
		}
		return parseBybitMyTrades(e, items, marketType, symbol)
	}

	nowMS := e.MilliSeconds()
	if until <= 0 {
		until = nowMS
	}
	if loopIntv > bybitHistoryWindowMS {
		loopIntv = bybitHistoryWindowMS
	}
	result := make([]*banexg.MyTrade, 0)
	seen := make(map[string]struct{})
	loopErr := bybitLoopTimeRange(since, until, loopIntv, direction, nowMS, func(start, end int64) (bool, *errs.Error) {
		clearBybitPagingArgs(args)
		setBybitTimeRangeArgs(args, start, end)
		if err := validateBybitTimeWindow(args); err != nil {
			return true, err
		}
		remLimit := limit
		if limit > 0 {
			remLimit = limit - len(result)
			if remLimit <= 0 {
				return true, nil
			}
		}
		items, err := fetchV5List(e, MethodPrivateGetV5ExecutionList, args, tryNum, remLimit, 100)
		if err != nil {
			return true, err
		}
		trades, err := parseBybitMyTrades(e, items, marketType, symbol)
		if err != nil {
			return true, err
		}
		for _, t := range trades {
			if t == nil {
				continue
			}
			key := t.ID
			if key == "" {
				key = t.Symbol + ":" + strconv.FormatInt(t.Timestamp, 10)
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			result = append(result, t)
			if limit > 0 && len(result) >= limit {
				return true, nil
			}
		}
		return false, nil
	})
	if loopErr != nil {
		return result, loopErr
	}
	return result, nil
}

func (e *Bybit) FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	args, market, marketType, _, err := e.loadBybitOrderArgs(symbol, params)
	if err != nil {
		return nil, err
	}
	if err := rejectBybitBefore(args); err != nil {
		return nil, err
	}
	// transaction-log does not accept symbol; use baseCoin for filtering when possible
	delete(args, "symbol")
	if market != nil {
		if _, ok := args["baseCoin"]; !ok && market.Base != "" {
			args["baseCoin"] = market.Base
		}
	}
	if inType != "" {
		args["type"] = inType
	}
	if ccy := utils.PopMapVal(args, banexg.ParamCurrency, ""); ccy != "" {
		args["currency"] = ccy
	}
	if _, ok := args["accountType"]; !ok {
		args["accountType"] = "UNIFIED"
	}
	tryNum := e.GetRetryNum(banexg.ApiFetchIncomeHistory, 1)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	cursor := utils.PopMapVal(args, banexg.ParamCursor, "")
	result := make([]*banexg.Income, 0)
	// read appends the rows of one time window; the venue lists them newest first
	read := func(start, end int64, want int) *errs.Error {
		req := utils.SafeParams(args)
		if start > 0 {
			req["startTime"] = start
		}
		if end > 0 {
			req["endTime"] = end
		}
		if cursor != "" {
			req[banexg.ParamCursor] = cursor
		}
		items, err := fetchV5List(e, MethodPrivateGetV5AccountTransactionLog, req, tryNum, want, 50)
		if err != nil {
			return err
		}
		arr, err := decodeBybitList[TransLogInfo](items)
		if err != nil {
			return err
		}
		var rows []*banexg.Income
		for i, item := range arr {
			income := parseBybitIncome(e, &item, items[i], marketType)
			if income == nil || symbol != "" && income.Symbol != symbol && income.Symbol != "" {
				continue
			}
			rows = append(rows, income)
		}
		slices.Reverse(rows)
		result = append(result, rows...)
		return nil
	}
	if since <= 0 {
		// the venue's default window (24h before until or now), newest rows first
		if err := read(0, until, limit); err != nil {
			return nil, err
		}
		return banexg.PageIncomes(result, since, limit), nil
	}
	// startTime alone covers one day, a request spans at most 7 days: walk the windows forward from since
	stop := until
	if stop <= 0 {
		stop = e.MilliSeconds()
	}
	for start := since; start <= stop && (limit <= 0 || len(result) < limit); start += bybitLogWindowMs + 1 {
		if err := read(start, min(start+bybitLogWindowMs, stop), 0); err != nil {
			return nil, err
		}
	}
	return banexg.PageIncomes(result, since, limit), nil
}

const bybitLogWindowMs = int64(7*24*time.Hour/time.Millisecond) - 1
