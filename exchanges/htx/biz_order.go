package htx

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	maxPageLinear = 100
	maxPageSpot   = 500
	hour48        = 48 * 3600 * 1000
)

// spotOrderType builds the HTX spot order type, e.g. buy-limit, sell-market, buy-limit-maker, buy-ioc.
func spotOrderType(odType, side, tif string, postOnly bool) (string, *errs.Error) {
	switch {
	case odType == banexg.OdTypeMarket:
		return side + "-market", nil
	case odType != banexg.OdTypeLimit:
		return "", errs.NewMsg(errs.CodeNotSupport, "htx spot order type not supported: %s", odType)
	case postOnly:
		return side + "-limit-maker", nil
	case tif == banexg.TimeInForceIOC:
		return side + "-ioc", nil
	case tif == banexg.TimeInForceFOK:
		return side + "-limit-fok", nil
	}
	return side + "-limit", nil
}

// Standard CreateOrder options per market: spot has no position side or reduce-only, contracts no quote cost.
const (
	spotOrderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdTrigger | banexg.OrdSLTP | banexg.OrdCost |
		banexg.OrdTriggerDir
	linearOrderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdReduceOnly | banexg.OrdTrigger | banexg.OrdSLTP | banexg.OrdPosSide
)

// CreateOrder places an order. Params triggerPrice / stopLossPrice / takeProfitPrice make a trigger order: a spot
// stop-limit order or a V5 contract algo order (id prefix "algo:"), see biz_trigger.go.
func (e *HTX) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	supported := banexg.OrderOpt(linearOrderOpts)
	if market.Spot {
		supported = spotOrderOpts
	} else if market.Inverse {
		supported = inverseOrderOpts
	}
	if err = banexg.RejectRenamed(args, "operator", banexg.ParamTriggerDirection, "lever_rate", banexg.ParamLeverage); err != nil {
		return nil, err
	}
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	o, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	trig, err := trigOf(odType, o)
	if err != nil {
		return nil, err
	}
	if trig != nil {
		if trig.price, err = e.PrecPrice(market, trig.price); err != nil {
			return nil, err
		}
	}
	isMarket := banexg.IsMarketOrder(odType)
	if o.TriggerDirection != "" && trig == nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "triggerDirection only applies to trigger orders")
	}
	if o.PostOnly && isMarket {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly only applies to resting limit orders")
	}
	if isMarket && odType != banexg.OdTypeMarket {
		price = 0 // *_market types never carry a limit price
	} else if !isMarket {
		if price, err = e.PrecPrice(market, price); err != nil {
			return nil, err
		}
	}
	var odId string
	send.Mark(o.ClientOrderID)
	switch {
	case market.Spot:
		odId, err = e.createSpot(market, odType, side, amount, price, o, trig, args)
	case market.Inverse:
		odId, err = e.createInverse(market, odType, side, amount, price, o, args)
	default:
		odId, err = e.createLinear(market, odType, side, amount, price, o, trig, args)
	}
	if err != nil {
		return nil, err
	}
	od := &banexg.Order{
		ID: odId, ClientOrderID: o.ClientOrderID, Symbol: market.Symbol, Type: odType, Side: side, Amount: amount, Price: price,
		Status: banexg.OdStatusOpen, Remaining: amount, TimeInForce: o.TimeInForce, PostOnly: o.PostOnly,
		Timestamp: e.MilliSeconds(), Info: banexg.InfoOf(map[string]interface{}{"order_id": odId}),
	}
	if trig != nil {
		od.Type, od.TriggerPrice = trigType(trig.kind, isMarket), trig.price
		setTrigPrices(od, trig.kind)
		if !market.Spot {
			od.ID = AlgoIdPrefix + odId
		}
	}
	od.Datetime = time.UnixMilli(od.Timestamp).UTC().Format(time.RFC3339)
	return od, nil
}

func (e *HTX) createSpot(market *banexg.Market, odType, side string, amount, price float64, o *banexg.OrderOpts,
	trig *trigSpec, args map[string]interface{}) (string, *errs.Error) {
	var typ string
	var err *errs.Error
	var operator string
	if trig != nil {
		if typ, err = spotStopType(side, odType, price, o); err != nil {
			return "", err
		}
		operator = trig.operator(side)
		if o.TriggerDirection != "" {
			operator = map[string]string{banexg.TriggerUp: "gte", banexg.TriggerDown: "lte"}[o.TriggerDirection]
		}
	} else if typ, err = spotOrderType(odType, side, o.TimeInForce, o.PostOnly); err != nil {
		return "", err
	}
	if len(o.ClientOrderID) > maxClientIdLen {
		return "", errs.NewMsg(errs.CodeParamInvalid, "htx client order id is at most %d chars", maxClientIdLen)
	}
	accId, err := e.spotAccID(args)
	if err != nil {
		return "", err
	}
	// a market buy is sized by quote value; every other order by base amount
	size := amount
	if odType == banexg.OdTypeMarket && side == banexg.OdSideBuy {
		cost := o.Cost
		if cost <= 0 {
			if price <= 0 {
				return "", errs.NewMsg(errs.CodeParamRequired, "htx spot market buy needs price or params.cost to size the order")
			}
			cost = amount * price
		}
		size = cost
	} else if size, err = e.PrecAmount(market, amount); err != nil {
		return "", err
	}
	body := banexg.AccParams(args, "account-id", accId, "symbol", market.ID, "type", typ, "amount", utils.FmtFloat(size), "source", "spot-api")
	if odType != banexg.OdTypeMarket {
		body["price"] = utils.FmtFloat(price)
	}
	if trig != nil {
		body["stop-price"], body["operator"] = utils.FmtFloat(trig.price), operator
	}
	if o.ClientOrderID != "" {
		body["client-order-id"] = o.ClientOrderID
	}
	return reqData[string](e, "CreateOrder", MethodSpotPostOrder, body)
}

// createLinear places a V5 contract order, or an algo order when trig is set. It returns the order id (algo id).
func (e *HTX) createLinear(market *banexg.Market, odType, side string, amount, price float64, o *banexg.OrderOpts,
	trig *trigSpec, args map[string]interface{}) (string, *errs.Error) {
	amount, err := e.PrecAmount(market, amount)
	if err != nil {
		return "", err
	}
	mode := utils.PopMapVal(args, banexg.ParamMarginMode, banexg.MarginCross)
	if mode, err = banexg.NormalizeMarginMode(mode); err != nil {
		return "", err
	}
	body := banexg.AccParams(args, "contract_code", market.ID, "margin_mode", mode, "side", side,
		"volume", utils.FmtFloat(math.Round(amount/market.ContractSize)))
	switch o.TimeInForce {
	case banexg.TimeInForceIOC:
		body["time_in_force"] = "ioc"
	case banexg.TimeInForceFOK:
		body["time_in_force"] = "fok"
	}
	if o.ClientOrderID != "" {
		if n, err_ := strconv.ParseInt(o.ClientOrderID, 10, 64); err_ != nil || n <= 0 {
			return "", errs.NewMsg(errs.CodeParamInvalid, "htx contract client order id must be a positive integer")
		}
		body[map[bool]string{true: "algo_client_order_id", false: "client_order_id"}[trig != nil]] = o.ClientOrderID
	}
	if o.ReduceOnly && (trig == nil || trig.kind == algoTrigger) { // take-profit / stop-loss orders only reduce
		body["reduce_only"] = 1
	}
	if o.PositionSide != "" {
		body["position_side"] = o.PositionSide
	}
	if trig != nil {
		return e.createAlgo(odType, price, o.PostOnly, trig, body)
	}
	switch {
	case odType != banexg.OdTypeMarket && odType != banexg.OdTypeLimit:
		return "", errs.NewMsg(errs.CodeNotSupport, "htx contract order type not supported: %s", odType)
	case o.PostOnly:
		body["type"] = "post_only"
	default:
		body["type"] = odType
	}
	if odType != banexg.OdTypeMarket {
		body["price"] = utils.FmtFloat(price)
	}
	res, err := reqData[struct {
		OrderId utils.Str `json:"order_id"`
	}](e, "CreateOrder", MethodLinPostOrder, body)
	return string(res.OrderId), err
}

// CancelOrder cancels by order id, or by params clientOrderId when id is empty.
func (e *HTX) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id == "" && cid == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	status := banexg.OdStatusCanceled
	if market.Inverse {
		if err = e.cancelInverse(market, id, cid, args); err != nil {
			return nil, err
		}
		return &banexg.Order{ID: id, ClientOrderID: cid, Symbol: market.Symbol, Status: status,
			Info: banexg.InfoOf(map[string]interface{}{"order_id": id})}, nil
	}
	if algoID, algo := algoParams(id, args); algo && !market.Spot {
		if err = e.cancelAlgo(market, algoID, cid, args); err != nil {
			return nil, err
		}
		return &banexg.Order{ID: AlgoIdPrefix + algoID, ClientOrderID: cid, Symbol: market.Symbol, Status: status,
			Info: banexg.InfoOf(map[string]interface{}{"algo_id": algoID})}, nil
	}
	if market.Spot {
		status = banexg.OdStatusCanceling // spot cancel is asynchronous
		if id != "" {
			_, err = reqData[string](e, "CancelOrder", MethodSpotCancelOrder, banexg.AccParams(args, "order-id", id))
		} else {
			_, err = reqData[string](e, "CancelOrder", MethodSpotCancelByCid, banexg.AccParams(args, "client-order-id", cid))
		}
	} else {
		body := banexg.AccParams(args, "contract_code", market.ID)
		if id != "" {
			body["order_id"] = id
		} else {
			body["client_order_id"] = cid
		}
		_, err = e.RequestData("CancelOrder", MethodLinCancelOrder, body)
	}
	if err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, ClientOrderID: cid, Symbol: market.Symbol, Status: status,
		Info: banexg.InfoOf(map[string]interface{}{"order_id": id})}, nil
}

func (e *HTX) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id == "" && cid == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	if market.Inverse {
		return e.fetchInverse(market, id, cid, args)
	}
	if algoID, algo := algoParams(id, args); algo && !market.Spot {
		return e.fetchAlgo(market, algoID, cid, args)
	}
	if market.Spot {
		method := MethodSpotGetOrder
		if id != "" {
			args["order-id"] = id
		} else {
			method, args["clientOrderId"] = MethodSpotGetOrderByCid, cid
		}
		items, infos, err := reqSingle[spotOrder](e, method, args)
		if err != nil {
			return nil, err
		}
		return parseSpotOrder(e, items, infos), nil
	}
	args["contract_code"] = market.ID
	args["margin_mode"] = utils.PopMapVal(args, banexg.ParamMarginMode, banexg.MarginCross)
	if id != "" {
		args["order_id"] = id
	} else {
		args["client_order_id"] = cid
	}
	item, info, err := reqSingle[linOrder](e, MethodLinGetOrder, args)
	if err != nil {
		return nil, err
	}
	return parseLinOrder(e, item, info), nil
}

// reqSingle requests a `data` object and returns it typed plus its Info.
func reqSingle[T any](e *HTX, method string, args map[string]interface{}) (*T, *banexg.Info, *errs.Error) {
	raw, err := reqData[json.RawMessage](e, "FetchOrder", method, args)
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeItem[T](raw)
}

func (e *HTX) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOpenOrders", symbol, since, limit, params, true)
}

// FetchOrders returns finished orders of one symbol inside a window of at most 48h (spot) / 90 days (contracts);
// without since it covers the last 48h. params: until, states.
func (e *HTX) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	return e.listOrders("FetchOrders", symbol, since, limit, params, false)
}

func (e *HTX) listOrders(caller, symbol string, since int64, limit int, params map[string]interface{}, open bool) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	var market *banexg.Market
	var err *errs.Error
	if symbol != "" {
		if args, market, err = e.LoadArgsMarket(symbol, params); err != nil {
			return nil, err
		}
	}
	marketType, _, err := e.LoadArgsMarketType(args, symbol)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	states := utils.PopMapVal(args, ParamStates, "")
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	var res []*banexg.Order
	if marketType == banexg.MarketInverse {
		if !open {
			return nil, errs.NewMsg(errs.CodeUnsupportMarket, "htx order history is not implemented for inverse swaps")
		}
		var err *errs.Error
		if res, err = e.listInverseOpen(market, limit, args); err != nil {
			return nil, err
		}
	} else if algo && marketType != banexg.MarketSpot {
		var err *errs.Error
		if res, err = e.listAlgo(market, since, until, limit, states, open, args); err != nil {
			return nil, err
		}
	} else if marketType == banexg.MarketSpot {
		accId, err := e.spotAccID(args)
		if err != nil {
			return nil, err
		}
		args["account-id"] = accId
		method := MethodSpotGetOpenOrders
		args["size"] = maxPageSpot
		if limit > 0 {
			args["size"] = min(limit, maxPageSpot)
		}
		if market != nil {
			args["symbol"] = market.ID
		}
		if !open {
			method = MethodSpotGetOrders
			if states == "" {
				states = spotStatePartCanc + "," + spotStateFilled + "," + spotStateCanceled
			}
			args["states"] = states
			if since > 0 {
				args["start-time"] = since
				args["end-time"] = min(since+hour48, e.MilliSeconds())
				if until > 0 {
					args["end-time"] = until
				}
			}
		}
		items, infos, err := reqList[spotOrder](e, caller, method, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSpotOrder(e, it, infos[i]))
		}
	} else {
		args["limit"] = maxPageLinear
		if limit > 0 {
			args["limit"] = min(limit, maxPageLinear)
		}
		args["margin_mode"] = utils.PopMapVal(args, banexg.ParamMarginMode, banexg.MarginCross)
		method := MethodLinGetOpens
		if market != nil {
			args["contract_code"] = market.ID
		}
		if !open {
			method = MethodLinGetHistory
			if states == "" {
				states = "filled,partially_canceled,canceled"
			}
			args["states"] = states
			if since > 0 {
				args["start_time"] = since
			}
			if until > 0 {
				args["end_time"] = until
			}
		}
		items, infos, err := reqList[linOrder](e, caller, method, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseLinOrder(e, it, infos[i]))
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if since > 0 {
		res = slices.DeleteFunc(res, func(o *banexg.Order) bool { return o.Timestamp < since })
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// spotStatus maps spot states; partial-canceled orders end as canceled with a partial fill.
func spotStatus(state string) string {
	switch state {
	case spotStateCreated, spotStateSubmitted:
		return banexg.OdStatusOpen
	case spotStatePartial:
		return banexg.OdStatusPartFilled
	case spotStateFilled:
		return banexg.OdStatusFilled
	case spotStateCanceling:
		return banexg.OdStatusCanceling
	case spotStatePartCanc, spotStateCanceled:
		return banexg.OdStatusCanceled
	}
	return state
}

// linStatus maps contract states, documented as strings but also seen as numbers.
func linStatus(state string) string {
	switch state {
	case "new", "1", "2", "3":
		return banexg.OdStatusOpen
	case "partially_filled", "4":
		return banexg.OdStatusPartFilled
	case "filled", "6":
		return banexg.OdStatusFilled
	case "partially_canceled", "canceled", "5", "7":
		return banexg.OdStatusCanceled
	case "11":
		return banexg.OdStatusCanceling
	case "rejected":
		return banexg.OdStatusRejected
	}
	return state
}

// splitSpotType splits "buy-limit-maker" into side and banexg order type plus time in force / post-only.
func splitSpotType(t string) (side, odType, tif string, postOnly bool) {
	side, kind, _ := strings.Cut(t, "-")
	switch kind {
	case "market":
		return side, banexg.OdTypeMarket, "", false
	case "limit-maker":
		return side, banexg.OdTypeLimit, banexg.TimeInForcePO, true
	case "ioc":
		return side, banexg.OdTypeLimit, banexg.TimeInForceIOC, false
	case "limit-fok", "stop-limit-fok":
		return side, banexg.OdTypeLimit, banexg.TimeInForceFOK, false
	}
	return side, banexg.OdTypeLimit, banexg.TimeInForceGTC, false
}

func parseSpotOrder(e *HTX, o *spotOrder, info *banexg.Info) *banexg.Order {
	side, odType, tif, postOnly := splitSpotType(o.Type)
	market := e.MarketByID(o.Symbol, banexg.MarketSpot)
	symbol := o.Symbol
	feeCcy := ""
	if market != nil {
		symbol = market.Symbol
		feeCcy = market.Quote
		if side == banexg.OdSideBuy {
			feeCcy = market.Base
		}
	}
	filled, cash := float64(o.FilledAmt), float64(o.FilledCash)
	amount := float64(o.Amount)
	cost := cash
	if odType == banexg.OdTypeMarket && side == banexg.OdSideBuy {
		amount = filled // a market buy is sized in quote; report the base amount that was bought
	}
	avg := 0.0
	if filled > 0 {
		avg = cash / filled
	}
	last := max(o.Finished, o.Canceled)
	od := &banexg.Order{
		Info: info, ID: string(o.Id), ClientOrderID: o.ClientId, Timestamp: o.Created, LastUpdateTimestamp: last,
		Datetime: time.UnixMilli(o.Created).UTC().Format(time.RFC3339), Status: spotStatus(o.State), Symbol: symbol,
		Type: odType, TimeInForce: tif, PostOnly: postOnly, Side: side, Price: float64(o.Price), Average: avg,
		Amount: amount, Filled: filled, Remaining: math.Max(0, amount-filled), Cost: cost,
	}
	if o.FilledFees != 0 {
		od.Fee = &banexg.Fee{Currency: feeCcy, Cost: float64(o.FilledFees)}
	}
	if o.StopPrice > 0 {
		kind := spotTrigKind(side, o.Operator)
		od.Type, od.TriggerPrice = trigType(kind, false), float64(o.StopPrice)
		setTrigPrices(od, kind)
	}
	return od
}

// linPosSide is the position side of a linear swap order or fill: an empty side is one-way mode (PosSideBoth).
func linPosSide(side string) string {
	if side = strings.ToLower(side); side == "" {
		return banexg.PosSideBoth
	}
	return side
}

func parseLinOrder(e *HTX, o *linOrder, info *banexg.Info) *banexg.Order {
	market := e.MarketByID(o.Code, banexg.MarketLinear)
	symbol, mul := o.Code, banexg.SizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	amount, filled := float64(o.Volume)*mul, float64(o.TradeVol)*mul
	odType, postOnly := o.Type, false
	if o.Type == "post_only" {
		odType, postOnly = banexg.OdTypeLimit, true
	}
	reduce := o.ReduceOnly == "true" || o.ReduceOnly == "1"
	ts := int64(o.Created)
	od := &banexg.Order{
		Info: info, ID: string(o.Id), ClientOrderID: string(o.ClientId), Timestamp: ts, LastUpdateTimestamp: int64(o.Updated),
		Datetime: time.UnixMilli(ts).UTC().Format(time.RFC3339), Status: linStatus(string(o.State)), Symbol: symbol,
		Type: odType, TimeInForce: strings.ToUpper(o.Tif), PositionSide: linPosSide(o.PosSide), Side: o.Side, Price: float64(o.Price),
		Average: float64(o.AvgPrice), Amount: amount, Filled: filled, Remaining: math.Max(0, amount-filled),
		Cost: float64(o.TradeTurn), PostOnly: postOnly, ReduceOnly: reduce,
	}
	if o.Fee != 0 {
		od.Fee = &banexg.Fee{Currency: o.FeeCurr, Cost: math.Abs(float64(o.Fee))}
	}
	return od
}

// FetchMyTrades lists fills of one symbol (ascending). Spot reaches 120 days, contracts 3 days; each call
// covers a window of at most 48h starting at since (default: the last 48h).
func (e *HTX) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Inverse {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "htx fills of coin-margined swaps are not implemented")
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	var res []*banexg.MyTrade
	if market.Spot {
		args["symbol"] = market.ID
		args["size"] = maxPageSpot
		if since > 0 {
			args["start-time"] = since
			args["end-time"] = min(since+hour48, e.MilliSeconds())
			if until > 0 {
				args["end-time"] = until
			}
		}
		items, infos, err := reqList[spotMatch](e, banexg.ApiFetchMyTrades, MethodSpotGetMatches, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSpotMatch(e, market, it, infos[i]))
		}
	} else {
		args["contract_code"] = market.ID
		args["limit"] = maxPageLinear
		if since > 0 {
			args["start_time"] = since
		}
		if until > 0 {
			args["end_time"] = until
		}
		items, infos, err := reqList[linFill](e, banexg.ApiFetchMyTrades, MethodLinGetFills, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseLinFill(market, it, infos[i]))
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	cums := map[string]float64{}
	for _, t := range res {
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
	}
	return res, nil
}

func parseSpotMatch(e *HTX, market *banexg.Market, m *spotMatch, info *banexg.Info) *banexg.MyTrade {
	side, odType, _, _ := splitSpotType(m.Type)
	amount, price := float64(m.FilledAmt), float64(m.Price)
	maker := m.Role == "maker"
	var fee *banexg.Fee
	if m.FilledFees != 0 {
		fee = &banexg.Fee{IsMaker: maker, Currency: e.SafeCurrencyCode(strings.ToUpper(m.FeeCurr)), Cost: float64(m.FilledFees)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(m.TradeId), Symbol: market.Symbol, Side: side, Type: odType, Amount: amount, Price: price,
			Cost: amount * price, Order: string(m.OrderId), Timestamp: m.Created, Maker: maker, Fee: fee, Info: info},
		ClientID: m.ClientId, Average: price, Info: info,
	}
}

func parseLinFill(market *banexg.Market, f *linFill, info *banexg.Info) *banexg.MyTrade {
	amount, price := float64(f.Volume)*market.ContractSize, float64(f.Price)
	maker := strings.EqualFold(f.Role, "maker")
	var fee *banexg.Fee
	if f.Fee != 0 {
		fee = &banexg.Fee{IsMaker: maker, Currency: f.FeeCurr, Cost: math.Abs(float64(f.Fee))}
	}
	odType := f.Type
	if odType == "post_only" {
		odType = banexg.OdTypeLimit
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(f.TradeId), Symbol: market.Symbol, Side: f.Side, Type: odType, Amount: amount, Price: price,
			Cost: amount * price, Order: string(f.OrderId), Timestamp: int64(f.Created), Maker: maker, Fee: fee, Info: info},
		ClientID: string(f.Client), PosSide: linPosSide(f.PosSide), Average: price, Info: info,
	}
}

var _ banexg.MyTradesFetcher = (*HTX)(nil)
