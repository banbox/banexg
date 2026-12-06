package gate

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const orderPageLimit = 100

// orderTif resolves Gate's time_in_force (gtc/ioc/poc/fok) from the order type and params.
func orderTif(odType string, args map[string]interface{}) (string, *errs.Error) {
	postOnly := utils.PopMapVal(args, banexg.ParamPostOnly, false) || odType == banexg.OdTypeLimitMaker
	tif := TifGTC
	if v, ok := tifMap[strings.ToUpper(utils.PopMapVal(args, banexg.ParamTimeInForce, ""))]; ok {
		tif = v
	}
	if odType == banexg.OdTypeMarket {
		if postOnly {
			return "", errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		if tif != TifFOK {
			tif = TifIOC
		}
	} else if postOnly {
		tif = TifPOC
	}
	return tif, nil
}

// orderIDArg returns the id used in the order path: the order id, or the t- prefixed client id.
func orderIDArg(id string, args map[string]interface{}) (string, *errs.Error) {
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id != "" {
		return id, nil
	}
	if cid == "" {
		return "", errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	return normClientId(cid)
}

// setClientText stores the caller's client order id as Gate `text`.
func setClientText(body map[string]interface{}) *errs.Error {
	cid := utils.PopMapVal(body, banexg.ParamClientOrderId, "")
	if cid == "" {
		return nil
	}
	text, err := normClientId(cid)
	body["text"] = text
	return err
}

func (e *Gate) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	sl := utils.PopMapVal(args, banexg.ParamStopLossPrice, 0.0)
	if sl == 0 {
		sl = utils.PopMapVal(args, banexg.ParamTriggerPrice, 0.0)
	}
	tp := utils.PopMapVal(args, banexg.ParamTakeProfitPrice, 0.0)
	if sl != 0 && tp != 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "gate trigger orders take one of stopLossPrice/takeProfitPrice; create two orders")
	}
	if sl != 0 || tp != 0 {
		return e.createTrigOrder(market, odType, side, amount, price, args, sl, tp)
	}
	tif, err := orderTif(odType, args)
	if err != nil {
		return nil, err
	}
	if err = setClientText(args); err != nil {
		return nil, err
	}
	if market.Spot {
		return e.createSpotOrder(market, odType, side, amount, price, tif, args)
	}
	return e.createFutOrder(market, odType, side, amount, price, tif, args)
}

// spotAmount returns the order amount string; market buys are sized in quote currency (cost).
func (e *Gate) spotAmount(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (string, *errs.Error) {
	if odType == banexg.OdTypeMarket && side == banexg.OdSideBuy {
		cost := utils.PopMapVal(args, banexg.ParamCost, 0.0)
		if cost <= 0 {
			cost = amount * price
		}
		if cost <= 0 {
			return "", errs.NewMsg(errs.CodeParamRequired, "gate spot market buy needs params cost (quote amount) or a reference price")
		}
		cost, err := e.PrecCost(market, cost)
		return fmtFloat(cost), err
	}
	amt, err := e.PrecAmount(market, amount)
	return fmtFloat(amt), err
}

func (e *Gate) createSpotOrder(market *banexg.Market, odType, side string, amount, price float64, tif string, body map[string]interface{}) (*banexg.Order, *errs.Error) {
	amt, err := e.spotAmount(market, odType, side, amount, price, body)
	if err != nil {
		return nil, err
	}
	body["currency_pair"], body["side"], body["amount"], body["time_in_force"] = market.ID, side, amt, tif
	body["type"] = banexg.OdTypeLimit
	if odType == banexg.OdTypeMarket {
		body["type"] = banexg.OdTypeMarket
	} else {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		body["price"] = fmtFloat(p)
	}
	if err = e.spotAcct(body); err != nil {
		return nil, err
	}
	o, info, err := requestItem[SpotOrder](e, "CreateOrder", MethodSpotPostOrder, body)
	if err != nil {
		return nil, err
	}
	return parseSpotOrder(e, o, info), nil
}

// futSize converts a base-unit amount to a signed contract count: an int64, or a decimal string for
// enable_decimal contracts (Gate's wire format for fractional sizes).
func (e *Gate) futSize(market *banexg.Market, side string, amount float64) (interface{}, *errs.Error) {
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	n := amt / sizeMul(market)
	decimal := market.Info["enable_decimal"] == true
	if decimal {
		n = math.Round(n*1e8) / 1e8
	} else {
		n = math.Round(n)
	}
	if n < 1 && !decimal || n <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum order size (%v)", amount, market.Precision.Amount)
	}
	if side == banexg.OdSideSell {
		n = -n
	}
	if decimal {
		return fmtFloat(n), nil
	}
	return int64(n), nil
}

// sizeKey is the order field carrying a futSize value: trigger orders take decimal sizes as `amount`.
func sizeKey(size interface{}) string {
	if _, ok := size.(string); ok {
		return "amount"
	}
	return "size"
}

// futPosArgs applies position-side semantics shared by plain and trigger futures orders. In hedge mode
// positionSide long/short with the opposite order side closes that position (reduce_only); closePosition
// sets size 0 with close (one-way) or auto_size (hedge).
func futPosArgs(body map[string]interface{}, side string, args map[string]interface{}) {
	posSide := strings.ToLower(utils.PopMapVal(args, banexg.ParamPositionSide, ""))
	reduce := utils.PopMapVal(args, banexg.ParamReduceOnly, false)
	if posSide == banexg.PosSideLong && side == banexg.OdSideSell || posSide == banexg.PosSideShort && side == banexg.OdSideBuy {
		reduce = true
	}
	if reduce {
		body["reduce_only"] = true
	}
	if utils.PopMapVal(args, banexg.ParamClosePosition, false) {
		body["size"] = int64(0)
		delete(body, "amount") // would take precedence over size
		if posSide == banexg.PosSideLong || posSide == banexg.PosSideShort {
			body["auto_size"] = "close_" + posSide
		} else {
			body["close"] = true
		}
	}
}

func (e *Gate) createFutOrder(market *banexg.Market, odType, side string, amount, price float64, tif string, body map[string]interface{}) (*banexg.Order, *errs.Error) {
	settle, err := settleOf(market)
	if err != nil {
		return nil, err
	}
	size, err := e.futSize(market, side, amount)
	if err != nil {
		return nil, err
	}
	body["settle"], body["contract"], body["size"], body["tif"] = settle, market.ID, size, tif
	if odType == banexg.OdTypeMarket {
		body["price"] = "0"
	} else {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		body["price"] = fmtFloat(p)
	}
	futPosArgs(body, side, body)
	if _, closing := body["close"]; closing || body["auto_size"] != nil {
		body["price"], body["tif"] = "0", TifIOC
	}
	o, info, err := requestItem[FutOrder](e, "CreateOrder", MethodFutPostOrder, body)
	if err != nil {
		return nil, err
	}
	return parseFutOrder(e, o, info, market), nil
}

func (e *Gate) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, trig := isTrigOrder(orderId, args); trig {
		return nil, errs.NewMsg(errs.CodeNotSupport, "gate cannot amend price-triggered orders; cancel and recreate")
	}
	id, err := orderIDArg(orderId, args)
	if err != nil {
		return nil, err
	}
	args["order_id"] = id
	if market.Spot {
		args["currency_pair"] = market.ID
		if amount > 0 {
			amt, err := e.PrecAmount(market, amount)
			if err != nil {
				return nil, err
			}
			args["amount"] = fmtFloat(amt)
		}
		if price > 0 {
			if args["price"], err = e.priceStr(market, price); err != nil {
				return nil, err
			}
		}
		if err = e.spotAcct(args); err != nil {
			return nil, err
		}
		o, info, err := requestItem[SpotOrder](e, "EditOrder", MethodSpotPatchOrder, args)
		if err != nil {
			return nil, err
		}
		return parseSpotOrder(e, o, info), nil
	}
	if args["settle"], err = settleOf(market); err != nil {
		return nil, err
	}
	if amount > 0 {
		if args["size"], err = e.futSize(market, strings.ToLower(side), amount); err != nil {
			return nil, err
		}
	}
	if price > 0 {
		if args["price"], err = e.priceStr(market, price); err != nil {
			return nil, err
		}
	}
	o, info, err := requestItem[FutOrder](e, "EditOrder", MethodFutPutOrder, args)
	if err != nil {
		return nil, err
	}
	return parseFutOrder(e, o, info, market), nil
}

func (e *Gate) priceStr(market *banexg.Market, price float64) (string, *errs.Error) {
	p, err := e.PrecPrice(market, price)
	return fmtFloat(p), err
}

func (e *Gate) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	return e.orderByID("CancelOrder", MethodSpotDelOrder, MethodFutDelOrder, MethodSpotDelPriceOrder, MethodFutDelPriceOrder, id, symbol, params)
}

func (e *Gate) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	return e.orderByID("FetchOrder", MethodSpotGetOrder, MethodFutGetOrder, MethodSpotGetPriceOrder, MethodFutGetPriceOrder, id, symbol, params)
}

// orderByID runs a single-order endpoint (get/cancel) for plain or price-triggered orders.
func (e *Gate) orderByID(caller, spotM, futM, spotTrigM, futTrigM, id, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	bare, trig := isTrigOrder(id, args)
	if !trig {
		if bare, err = orderIDArg(id, args); err != nil {
			return nil, err
		}
	}
	args["order_id"] = bare
	if !market.Spot {
		if args["settle"], err = settleOf(market); err != nil {
			return nil, err
		}
	} else if !trig {
		args["currency_pair"] = market.ID
		if err = e.spotAcct(args); err != nil {
			return nil, err
		}
	}
	switch {
	case market.Spot && trig:
		o, info, err := requestItem[SpotTrigOrder](e, caller, spotTrigM, args)
		if err != nil {
			return nil, err
		}
		return parseSpotTrigOrder(e, o, info), nil
	case market.Spot:
		o, info, err := requestItem[SpotOrder](e, caller, spotM, args)
		if err != nil {
			return nil, err
		}
		return parseSpotOrder(e, o, info), nil
	case trig:
		o, info, err := requestItem[FutTrigOrder](e, caller, futTrigM, args)
		if err != nil {
			return nil, err
		}
		return parseFutTrigOrder(e, o, info, market), nil
	}
	o, info, err := requestItem[FutOrder](e, caller, futM, args)
	if err != nil {
		return nil, err
	}
	return parseFutOrder(e, o, info, market), nil
}

// orderQuery resolves the market type, optional market and shared paging args of order listings.
func (e *Gate) orderQuery(symbol string, since int64, limit int, params map[string]interface{}) (map[string]interface{}, *banexg.Market, string, *errs.Error) {
	args := utils.SafeParams(params)
	var market *banexg.Market
	var err *errs.Error
	marketType := ""
	if symbol != "" {
		if args, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, nil, "", err
		}
		marketType = market.Type
	} else if marketType, _, err = e.LoadArgsMarketType(args); err != nil {
		return nil, nil, "", err
	}
	if marketType != banexg.MarketSpot {
		if args["settle"], err = settleOfType(marketType); err != nil {
			return nil, nil, "", err
		}
	}
	if limit <= 0 || limit > orderPageLimit {
		limit = orderPageLimit
	}
	args["limit"] = limit
	if since > 0 {
		args["from"] = since / 1000
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["to"] = until / 1000
	}
	return args, market, marketType, nil
}

// FetchOpenOrders lists open orders. ParamAlgoOrder lists price-triggered orders instead and
// ParamFullSnapshot returns both classes, failing when any class hits the page limit.
func (e *Gate) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, 0, limit, params)
	if err != nil {
		return nil, err
	}
	snapshot := utils.PopMapVal(args, banexg.ParamFullSnapshot, false)
	algoOnly := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	delete(args, "from")
	delete(args, "to")
	var res []*banexg.Order
	if !algoOnly {
		want := limit
		if snapshot {
			want = 0 // one page: a full page proves truncation
		}
		if res, err = e.listOpenOrders(marketType, market, utils.SafeParams(args), want); err != nil {
			return nil, err
		}
	}
	if algoOnly || snapshot {
		algo, err := e.listTrigOrders(marketType, market, "open", utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		res = append(res, algo...)
	}
	if snapshot && len(res) >= args["limit"].(int) {
		return nil, errs.NewMsg(errs.CodeRunTime, "open order snapshot reached gate page limit: %v", args["limit"])
	}
	return filterSince(res, since), nil
}

func filterSince(orders []*banexg.Order, since int64) []*banexg.Order {
	if since <= 0 {
		return orders
	}
	res := orders[:0]
	for _, o := range orders {
		if o.Timestamp >= since {
			res = append(res, o)
		}
	}
	return res
}

func (e *Gate) listOpenOrders(marketType string, market *banexg.Market, args map[string]interface{}, want int) ([]*banexg.Order, *errs.Error) {
	var res []*banexg.Order
	if marketType == banexg.MarketSpot {
		// /spot/open_orders groups orders by currency pair
		var groups []*struct {
			CurrencyPair string `json:"currency_pair"`
			Orders       []SpotOrder
		}
		req := accParams(args)
		if v := args[ParamAccountType]; v != nil {
			req[ParamAccountType] = v
		}
		if err := e.spotAcct(req); err != nil {
			return nil, err
		}
		// page size is per pair: keep paging while some pair returned a full page
		for page := 1; ; page++ {
			req["page"] = page
			raw, err := request(e, "FetchOpenOrders", MethodSpotGetOpenOrders, req)
			if err != nil {
				return nil, err
			}
			groups = nil
			if err = unmarshalTo(raw, &groups); err != nil {
				return nil, err
			}
			full := false
			for _, g := range groups {
				full = full || len(g.Orders) >= orderPageLimit
				for i := range g.Orders {
					if market == nil || market.ID == g.Orders[i].CurrencyPair {
						res = append(res, parseSpotOrder(e, &g.Orders[i], nil))
					}
				}
			}
			if !full || len(res) >= want {
				return res, nil
			}
		}
	}
	args["status"] = "open"
	if market != nil {
		args["contract"] = market.ID
	}
	return e.pageFutOrders(MethodFutGetOrders, "FetchOpenOrders", marketType, market, args, want)
}

// pageList reads a listing page by page ("offset" paging or 1-based "page") until a short page or want rows
// (want <= 0 reads one page); the page size is the order page limit, or want when smaller.
func pageList[T any](e *Gate, caller, method string, args map[string]interface{}, want int, pageArg string) ([]*T, []map[string]interface{}, *errs.Error) {
	if want <= 0 {
		want = orderPageLimit
	}
	size := min(want, orderPageLimit)
	args["limit"] = size
	var items []*T
	var infos []map[string]interface{}
	for i := 0; ; i++ {
		args[pageArg] = i + 1
		if pageArg == "offset" {
			args[pageArg] = i * size
		}
		part, pinfos, err := requestList[T](e, caller, method, args)
		if err != nil {
			return nil, nil, err
		}
		items, infos = append(items, part...), append(infos, pinfos...)
		if len(part) < size || len(items) >= want {
			break
		}
	}
	n := min(len(items), want)
	return items[:n], infos[:n], nil
}

// pageFutOrders reads futures order pages (offset paging) up to want orders.
func (e *Gate) pageFutOrders(method, caller, marketType string, market *banexg.Market, args map[string]interface{}, want int) ([]*banexg.Order, *errs.Error) {
	items, infos, err := pageList[FutOrder](e, caller, method, args, want, "offset")
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(items))
	for i, it := range items {
		m := market
		if m == nil {
			m = e.marketByID(it.Contract, marketType)
		}
		res = append(res, parseFutOrder(e, it, infos[i], m))
	}
	return res, nil
}

func (e *Gate) listTrigOrders(marketType string, market *banexg.Market, status string, args map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args["status"] = status
	delete(args, "from")
	delete(args, "to")
	var res []*banexg.Order
	if marketType == banexg.MarketSpot {
		if market != nil {
			args["market"] = market.ID
		}
		if err := e.spotAcct(args); err != nil {
			return nil, err
		}
		items, infos, err := requestList[SpotTrigOrder](e, "FetchOrders", MethodSpotGetPriceOrders, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSpotTrigOrder(e, it, infos[i]))
		}
		return res, nil
	}
	if market != nil {
		args["contract"] = market.ID
	}
	items, infos, err := requestList[FutTrigOrder](e, "FetchOrders", MethodFutGetPriceOrders, args)
	if err != nil {
		return nil, err
	}
	for i, it := range items {
		res = append(res, parseFutTrigOrder(e, it, infos[i], e.marketByID(it.Initial.Contract, marketType)))
	}
	return res, nil
}

// FetchOrders lists finished orders (ParamAlgoOrder: finished price-triggered orders). Spot requires a symbol.
func (e *Gate) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, since, limit, params)
	if err != nil {
		return nil, err
	}
	if utils.PopMapVal(args, banexg.ParamAlgoOrder, false) {
		return e.listTrigOrders(marketType, market, "finished", args)
	}
	if marketType == banexg.MarketSpot {
		if market == nil {
			return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for gate spot FetchOrders")
		}
		args["currency_pair"] = market.ID
		if err = e.spotAcct(args); err != nil {
			return nil, err
		}
		if _, ok := args["status"]; !ok {
			args["status"] = "finished"
		}
		items, infos, err := pageList[SpotOrder](e, "FetchOrders", MethodSpotGetOrders, args, limit, "page")
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.Order, 0, len(items))
		for i, it := range items {
			res = append(res, parseSpotOrder(e, it, infos[i]))
		}
		return res, nil
	}
	method := MethodFutGetOrders
	if _, ok := args["status"]; !ok {
		args["status"] = "finished"
	}
	if args["from"] != nil || args["to"] != nil {
		method = MethodFutGetOrdersRange
		delete(args, "status")
	}
	if market != nil {
		args["contract"] = market.ID
	}
	return e.pageFutOrders(method, "FetchOrders", marketType, market, args, limit)
}

func mapTif(tif string) string {
	for k, v := range tifMap {
		if v == tif && k != banexg.TimeInForceGTX {
			return k
		}
	}
	return ""
}

func orderTypeOf(isMarket bool, tif string) string {
	switch {
	case isMarket:
		return banexg.OdTypeMarket
	case tif == TifPOC:
		return banexg.OdTypeLimitMaker
	}
	return banexg.OdTypeLimit
}

func parseSpotOrder(e *Gate, o *SpotOrder, info map[string]interface{}) *banexg.Order {
	market := e.marketByID(o.CurrencyPair, banexg.MarketSpot)
	symbol := o.CurrencyPair
	if market != nil {
		symbol = market.Symbol
	}
	amount, left := float64(o.Amount), float64(o.Left)
	filled := float64(o.FilledAmount)
	if filled == 0 && float64(o.AvgDealPrice) > 0 {
		filled = float64(o.FilledTotal) / float64(o.AvgDealPrice)
	}
	if o.Type == banexg.OdTypeMarket && o.Side == banexg.OdSideBuy {
		amount, left = filled, 0 // market buys are sized in quote currency
	} else if filled == 0 {
		filled = amount - left
	}
	status := banexg.OdStatusOpen
	switch {
	case o.Status == "closed":
		status = banexg.OdStatusFilled
	case o.Status == "cancelled":
		status = banexg.OdStatusCanceled
	case filled > 0:
		status = banexg.OdStatusPartFilled
	}
	var fee *banexg.Fee
	if o.Fee != 0 {
		fee = &banexg.Fee{Currency: o.FeeCurrency, Cost: float64(o.Fee)}
	}
	ts, upd := int64(o.CreateTimeMs), int64(o.UpdateTimeMs)
	return &banexg.Order{
		Info:                info,
		ID:                  o.Id,
		ClientOrderID:       o.Text,
		Timestamp:           ts,
		LastUpdateTimestamp: upd,
		Status:              status,
		Symbol:              symbol,
		Type:                orderTypeOf(o.Type == banexg.OdTypeMarket, o.TimeInForce),
		TimeInForce:         mapTif(o.TimeInForce),
		Side:                o.Side,
		Price:               float64(o.Price),
		Average:             float64(o.AvgDealPrice),
		Amount:              amount,
		Filled:              filled,
		Remaining:           math.Max(left, 0),
		Cost:                float64(o.FilledTotal),
		PostOnly:            o.TimeInForce == TifPOC,
		Fee:                 fee,
	}
}

func parseFutOrder(e *Gate, o *FutOrder, info map[string]interface{}, market *banexg.Market) *banexg.Order {
	symbol, mul := o.Contract, sizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	size, left := float64(o.Size), float64(o.Left)
	side := banexg.OdSideBuy
	if size < 0 {
		side = banexg.OdSideSell
	}
	status := banexg.OdStatusOpen
	if o.Status == "finished" {
		status = banexg.OdStatusCanceled
		if o.FinishAs == "filled" || o.FinishAs == "auto_deleveraged" || left == 0 && size != 0 {
			status = banexg.OdStatusFilled
		}
	} else if math.Abs(size) > math.Abs(left) {
		status = banexg.OdStatusPartFilled
	}
	ts := int64(o.CreateTimeMs)
	if ts == 0 {
		ts = secToMs(o.CreateTime)
	}
	upd := int64(o.FinishTimeMs)
	if upd == 0 {
		upd = secToMs(max(o.FinishTime, o.UpdateTime))
	}
	filled := (math.Abs(size) - math.Abs(left)) * mul
	cost := 0.0
	if market != nil && market.Linear {
		cost = filled * float64(o.FillPrice)
	}
	return &banexg.Order{
		Info:                info,
		ID:                  o.Id.String(),
		ClientOrderID:       o.Text,
		Timestamp:           ts,
		LastUpdateTimestamp: upd,
		Status:              status,
		Symbol:              symbol,
		Type:                orderTypeOf(o.Price == 0 && o.Tif == TifIOC, o.Tif),
		TimeInForce:         mapTif(o.Tif),
		Side:                side,
		Price:               float64(o.Price),
		Average:             float64(o.FillPrice),
		Amount:              math.Abs(size) * mul,
		Filled:              filled,
		Remaining:           math.Abs(left) * mul,
		Cost:                cost,
		PostOnly:            o.Tif == TifPOC,
		ReduceOnly:          o.IsReduceOnly,
	}
}
