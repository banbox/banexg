package bingx

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// orderTypes maps BingX order types to banexg types.
var orderTypes = map[string]string{
	"LIMIT": banexg.OdTypeLimit, "MARKET": banexg.OdTypeMarket,
	"STOP_MARKET": banexg.OdTypeStopMarket, "TAKE_PROFIT_MARKET": banexg.OdTypeTakeProfitMarket,
	"STOP": banexg.OdTypeStopLimit, "TAKE_PROFIT": banexg.OdTypeTakeProfitLimit,
	"TRAILING_STOP_MARKET": banexg.OdTypeTrailingStopMarket,
}

// orderStatus maps BingX states (spelled with or without underscore) to banexg statuses.
func orderStatus(state string) string {
	switch strings.ToUpper(state) {
	case stNew, stPending:
		return banexg.OdStatusOpen
	case stPartially, "PARTIALLYFILLED":
		return banexg.OdStatusPartFilled
	case stFilled:
		return banexg.OdStatusFilled
	case stCanceled, "CANCELLED":
		return banexg.OdStatusCanceled
	case stFailed:
		return banexg.OdStatusRejected
	}
	return strings.ToLower(state)
}

// fillSettle selects the settlement currency of a swap history query from the market: the endpoints default
// to USDT, so a USDC symbol would otherwise be searched in the wrong wallet.
func fillSettle(args map[string]interface{}, m *banexg.Market) {
	if _, ok := args[banexg.ParamCurrency]; !ok && m != nil && !m.Spot && m.Settle != "" {
		args[banexg.ParamCurrency] = m.Settle
	}
}

// wireTif maps the time in force and post-only options to the BingX value ("" keeps the exchange default GTC).
func wireTif(odType, tif string, postOnly bool) (string, *errs.Error) {
	switch tif {
	case "", banexg.TimeInForceGTC:
		tif = ""
	case banexg.TimeInForceIOC, banexg.TimeInForceFOK:
	default:
		return "", errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce for bingx: %s", tif)
	}
	if postOnly {
		if odType == banexg.OdTypeMarket {
			return "", errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		tif = "PostOnly"
	}
	return tif, nil
}

// CreateOrder places a spot or linear swap order. Spot market buys are sized by quote value (params cost, or
// amount*price when a price is given). Swap conditional orders come from params stopLossPrice/takeProfitPrice/
// triggerPrice (+triggerBy). Hedge accounts use positionSide LONG/SHORT; reduceOnly is mapped to the opposite side.
func (e *BingX) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	supported := banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly
	if market.Spot {
		supported |= banexg.OrdCost
	} else {
		supported |= banexg.OrdReduceOnly | banexg.OrdPosSide | banexg.OrdTrigger | banexg.OrdSLTP | banexg.OrdTriggerBy
	}
	if err = banexg.RejectRenamed(args, "workingType", banexg.ParamTriggerBy); err != nil {
		return nil, err
	}
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	if err = banexg.CheckReduceSide(side, opts); err != nil {
		return nil, err
	}
	cid := opts.ClientOrderID
	if len(cid) > maxClientIdLen {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "bingx client order id is at most %d chars", maxClientIdLen)
	}
	tif, err := wireTif(odType, opts.TimeInForce, opts.PostOnly)
	if err != nil {
		return nil, err
	}
	body := banexg.AccParams(args, "symbol", market.ID, "side", strings.ToUpper(side))
	if market.Spot {
		if args[banexg.ParamAlgoOrder] != nil {
			return nil, errs.NewMsg(errs.CodeNotSupport, "bingx adapter supports trigger orders on swap markets only")
		}
		err = e.buildSpotOrder(body, market, odType, side, amount, price, opts.Cost)
	} else {
		err = e.buildSwapOrder(body, market, odType, side, amount, price, opts, args)
	}
	if err != nil {
		return nil, err
	}
	if tif != "" {
		body["timeInForce"] = tif
	}
	if cid != "" {
		if market.Spot {
			body["newClientOrderId"] = cid
		} else {
			body["clientOrderId"] = cid
		}
	}
	method := MethodSpotPostOrder
	key := ""
	if !market.Spot {
		method, key = MethodLinPostOrder, "order"
	}
	send.Mark(cid)
	rsp, info, err := reqItem[order](e, "CreateOrder", method, key, body)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(rsp, market.Type, info)
	// the placement response carries only part of the order: complete it from the request
	od.Symbol, od.Side, od.Amount, od.Remaining = market.Symbol, side, amount, math.Max(0, amount-od.Filled)
	if t := orderTypes[stringify(body["type"])]; t != "" {
		od.Type = t
	}
	if od.Price == 0 {
		od.Price = price
	}
	od.TimeInForce, od.PostOnly = opts.TimeInForce, opts.PostOnly
	if od.ClientOrderID == "" {
		od.ClientOrderID = cid
	}
	if od.Timestamp == 0 {
		od.Timestamp = e.MilliSeconds()
		od.Datetime = time.UnixMilli(od.Timestamp).UTC().Format(time.RFC3339)
	}
	if od.Status == "" {
		od.Status = banexg.OdStatusOpen
	}
	return od, nil
}

func (e *BingX) buildSpotOrder(body map[string]interface{}, market *banexg.Market, odType, side string, amount, price, cost float64) *errs.Error {
	switch odType {
	case banexg.OdTypeMarket:
		body["type"] = "MARKET"
		if cost <= 0 && side == banexg.OdSideBuy && price > 0 {
			cost = amount * price
		}
		if side == banexg.OdSideBuy && cost > 0 {
			cost, err := e.PrecCost(market, cost)
			if err != nil {
				return err
			}
			body["quoteOrderQty"] = cost
			return nil
		}
	case banexg.OdTypeLimit:
		body["type"] = "LIMIT"
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return err
		}
		body["price"] = p
	default:
		return errs.NewMsg(errs.CodeNotSupport, "bingx spot order type not supported: %s", odType)
	}
	q, err := e.PrecAmount(market, amount)
	if err != nil {
		return err
	}
	body["quantity"] = q
	return nil
}

func (e *BingX) buildSwapOrder(body map[string]interface{}, market *banexg.Market, odType, side string, amount, price float64,
	opts *banexg.OrderOpts, args map[string]interface{}) *errs.Error {
	isMarket := odType == banexg.OdTypeMarket
	if !isMarket && odType != banexg.OdTypeLimit {
		return errs.NewMsg(errs.CodeNotSupport, "bingx swap order type not supported: %s", odType)
	}
	q, err := e.PrecAmount(market, amount)
	if err != nil {
		return err
	}
	body["quantity"] = q
	if !isMarket {
		if price, err = e.PrecPrice(market, price); err != nil {
			return err
		}
		body["price"] = price
	}
	typ := "LIMIT"
	if isMarket {
		typ = "MARKET"
	}
	closing, err := e.swapTrigger(&typ, body, market, isMarket, opts)
	if err != nil {
		return err
	}
	body["type"] = typ
	reduce := opts.ReduceOnly || closing
	posSide := strings.ToUpper(opts.PositionSide)
	if posSide == "" {
		hedged, err := e.isHedged(args)
		if err != nil {
			return err
		}
		posSide = "BOTH"
		if hedged {
			posSide = "LONG"
			if side == banexg.OdSideSell {
				posSide = "SHORT"
			}
			if reduce { // closing: a buy reduces the SHORT side
				posSide = map[string]string{"LONG": "SHORT", "SHORT": "LONG"}[posSide]
			}
		}
	}
	body["positionSide"] = posSide
	if reduce && posSide == "BOTH" {
		body["reduceOnly"] = "true"
	}
	if wt, err := banexg.PopTriggerBy(map[string]interface{}{banexg.ParamTriggerBy: opts.TriggerBy}, workingTypes); err != nil {
		return err
	} else if wt != "" {
		body["workingType"] = wt
	}
	return nil
}

// swapTrigger turns stopLossPrice/takeProfitPrice/triggerPrice (at most one) into the BingX conditional type and
// stopPrice; closing reports a stop loss or take profit, which reduces the position.
func (e *BingX) swapTrigger(typ *string, body map[string]interface{}, market *banexg.Market, isMarket bool,
	opts *banexg.OrderOpts) (closing bool, err *errs.Error) {
	n := 0
	for _, t := range []struct {
		price         float64
		market, limit string
		closing       bool
	}{
		{opts.StopLossPrice, "STOP_MARKET", "STOP", true},
		{opts.TakeProfitPrice, "TAKE_PROFIT_MARKET", "TAKE_PROFIT", true},
		{opts.TriggerPrice, "TRIGGER_MARKET", "TRIGGER_LIMIT", false},
	} {
		if t.price <= 0 {
			continue
		}
		if n++; n > 1 {
			return false, errs.NewMsg(errs.CodeParamInvalid, "bingx orders take one of stopLossPrice/takeProfitPrice/triggerPrice")
		}
		if body["stopPrice"], err = e.PrecPrice(market, t.price); err != nil {
			return false, err
		}
		*typ, closing = t.limit, t.closing
		if isMarket {
			*typ = t.market
		}
	}
	return closing, nil
}

// orderRef adds orderId or the client id (clientKey differs between spot and swap) to the request.
func orderRef(body map[string]interface{}, id, cid, clientKey string) *errs.Error {
	switch {
	case id != "":
		body["orderId"] = id
	case cid != "":
		body[clientKey] = cid
	default:
		return errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	return nil
}

// CancelOrder cancels by order id, or by params clientOrderId when id is empty.
func (e *BingX) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	body := banexg.AccParams(args, "symbol", market.ID)
	method, key, cidKey := MethodSpotCancelOrder, "", "clientOrderID"
	if !market.Spot {
		method, key, cidKey = MethodLinCancelOrder, "order", "clientOrderId"
	}
	if err = orderRef(body, id, cid, cidKey); err != nil {
		return nil, err
	}
	rsp, info, err := reqItem[order](e, "CancelOrder", method, key, body)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(rsp, market.Type, info)
	od.Symbol, od.Status = market.Symbol, banexg.OdStatusCanceled
	if od.ID == "" {
		od.ID = id
	}
	if od.ClientOrderID == "" {
		od.ClientOrderID = cid
	}
	return od, nil
}

func (e *BingX) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	body := banexg.AccParams(args, "symbol", market.ID)
	method, key, cidKey := MethodSpotGetOrder, "", "clientOrderID"
	if !market.Spot {
		method, key, cidKey = MethodLinGetOrder, "order", "clientOrderId"
	}
	if err = orderRef(body, id, cid, cidKey); err != nil {
		return nil, err
	}
	rsp, info, err := reqItem[order](e, "FetchOrder", method, key, body)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(rsp, market.Type, info), nil
}

func (e *BingX) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOpenOrders", symbol, since, limit, params, true)
}

// FetchOrders returns finished orders of one symbol. Spot pages through historyOrders (100 per page); swap
// queries allOrders over a window of at most 7 days starting at since (default: the latest orders).
// params: until, status (spot FILLED/CANCELED/FAILED), currency (swap USDT/USDC).
func (e *BingX) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	return e.listOrders("FetchOrders", symbol, since, limit, params, false)
}

func (e *BingX) listOrders(caller, symbol string, since int64, limit int, params map[string]interface{}, open bool) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	var market *banexg.Market
	var err *errs.Error
	if symbol != "" {
		if args, market, err = e.LoadArgsMarket(symbol, params); err != nil {
			return nil, err
		}
		args["symbol"] = market.ID
	}
	marketType, _, err := e.LoadArgsMarketType(args, symbol)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	var res []*banexg.Order
	collect := func(items []*order, infos []*banexg.Info) {
		for i, it := range items {
			res = append(res, e.parseOrder(it, marketType, infos[i]))
		}
	}
	switch {
	case marketType == banexg.MarketSpot && open:
		items, infos, err := reqList[order](e, caller, MethodSpotGetOpenOrders, "orders", args)
		if err != nil {
			return nil, err
		}
		collect(items, infos)
	case marketType == banexg.MarketSpot:
		if since > 0 {
			args["startTime"] = since
		}
		if until > 0 {
			args["endTime"] = until
		}
		args["pageSize"] = maxPageSpot
		for page := 1; page <= 100; page++ {
			args["pageIndex"] = page
			items, infos, err := reqList[order](e, caller, MethodSpotGetHistory, "orders", utils.SafeParams(args))
			if err != nil {
				return nil, err
			}
			collect(items, infos)
			if len(items) < maxPageSpot {
				break
			}
			if limit > 0 && since <= 0 && len(res) >= limit {
				break // newest first: the first pages already hold the latest orders
			}
			// with since every page is read: the earliest `limit` orders after since sit on the last pages
		}
	case open:
		items, infos, err := reqList[order](e, caller, MethodLinGetOpens, "orders", args)
		if err != nil {
			return nil, err
		}
		collect(items, infos)
	default:
		fillSettle(args, market)
		args["limit"] = maxPageLinear
		if limit > 0 {
			args["limit"] = min(limit, maxPageLinear)
		}
		if since > 0 {
			args["startTime"] = since
			args["endTime"] = min(since+day7, e.MilliSeconds())
			if until > 0 {
				args["endTime"] = until
			}
		} else if until > 0 {
			args["endTime"] = until
			args["startTime"] = until - day7
		}
		items, infos, err := reqList[order](e, caller, MethodLinGetHistory, "orders", args)
		if err != nil {
			return nil, err
		}
		collect(items, infos)
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if since > 0 {
		res = slices.DeleteFunc(res, func(o *banexg.Order) bool { return o.Timestamp < since })
	}
	return utils.Clip(res, since <= 0, limit), nil
}

// EditOrder changes the quantity of an open swap LIMIT order; the exchange cannot change the price, so a
// different price is refused instead of silently ignored.
func (e *BingX) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Spot {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "bingx cannot amend spot orders: %s", symbol)
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID)
	if err != nil {
		return nil, err
	}
	cid := opts.ClientOrderID
	if price > 0 {
		cur, err := e.FetchOrder(symbol, orderId, banexg.AccParams(args, banexg.ParamClientOrderId, cid))
		if err != nil {
			return nil, err
		}
		if math.Abs(cur.Price-price) > 1e-12*math.Max(1, price) {
			return nil, errs.NewMsg(errs.CodeNotSupport, "bingx amend changes only the quantity of a limit order, not its price")
		}
	}
	q, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	body := banexg.AccParams(args, "symbol", market.ID, "quantity", q)
	if err = orderRef(body, orderId, cid, "clientOrderId"); err != nil {
		return nil, err
	}
	res, info, err := reqItem[order](e, "EditOrder", MethodLinPostAmend, "", body)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(res, market.Type, info)
	od.Symbol, od.Side, od.Amount, od.Status = market.Symbol, side, q, banexg.OdStatusOpen
	return od, nil
}

func parseTs(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func (e *BingX) parseOrder(o *order, marketType string, info *banexg.Info) *banexg.Order {
	market := e.MarketByID(o.Symbol, marketType)
	symbol := o.Symbol
	feeCcy := o.FeeAsset
	if market != nil {
		symbol = market.Symbol
		if !market.Spot {
			feeCcy = market.Settle
		}
	}
	odType := orderTypes[strings.ToUpper(o.Type)]
	if odType == "" {
		odType = strings.ToLower(o.Type)
	}
	amount, filled := float64(o.OrigQty), float64(o.ExecQty)
	cost := float64(o.CumQuote + o.CumQuoteQty)
	if amount == 0 && o.OrigQuote > 0 {
		amount = filled // a spot market buy sized by quote value reports the bought base amount
	}
	avg := float64(o.AvgPrice)
	if avg == 0 && filled > 0 {
		avg = cost / filled
	}
	ts := o.Time
	if ts == 0 {
		ts = o.TransactT
	}
	od := &banexg.Order{
		Info: info, ID: string(o.OrderId), ClientOrderID: o.ClientId, Timestamp: ts, LastUpdateTimestamp: o.UpdateTime,
		Datetime: parseTs(ts), Status: orderStatus(o.Status), Symbol: symbol, Type: odType, Side: strings.ToLower(o.Side),
		PositionSide: strings.ToLower(o.PosSide), Price: float64(o.Price), Average: avg, Amount: amount, Filled: filled,
		Remaining: math.Max(0, amount-filled), Cost: cost, StopPrice: float64(o.StopPrice), PostOnly: o.PostOnly,
		ReduceOnly: o.ReduceOnly == "true",
	}
	// swap commission is negative when paid (positive: rebate); spot fees are reported unsigned
	if fee := float64(o.Fee) - float64(o.Commission); fee != 0 {
		od.Fee = &banexg.Fee{Currency: feeCcy, Cost: fee}
	}
	return od
}

// FetchMyTrades lists fills ascending. Spot reaches back 7 days (default: the last 24h); swap queries
// fillHistory in a window of at most 7 days starting at since (default: the last 24h). params: until, orderId, currency.
func (e *BingX) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["symbol"] = market.ID
	now := e.MilliSeconds()
	var res []*banexg.MyTrade
	if market.Spot {
		if since > 0 {
			args["startTime"] = since
		}
		if until > 0 {
			args["endTime"] = until
		}
		args["limit"] = 1000
		items, infos, err := reqList[spotFill](e, banexg.ApiFetchMyTrades, MethodSpotGetMyTrades, "fills", args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSpotFill(market, it, infos[i]))
		}
	} else {
		start := since
		if start <= 0 {
			start = now - 24*3600*1000
		}
		end := min(start+day7, now)
		if until > 0 {
			end = until
		}
		fillSettle(args, market)
		args["startTs"], args["endTs"], args["pageSize"] = start, end, maxPageLinear
		items, infos, err := reqList[swapFill](e, banexg.ApiFetchMyTrades, MethodLinGetFills, "fill_history_orders", args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSwapFill(market, it, infos[i]))
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	res = utils.Clip(res, since <= 0, limit)
	cums := map[string]float64{}
	for _, t := range res {
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
	}
	return res, nil
}

func parseSpotFill(market *banexg.Market, f *spotFill, info *banexg.Info) *banexg.MyTrade {
	side := banexg.OdSideSell
	if f.IsBuyer {
		side = banexg.OdSideBuy
	}
	amount, price := float64(f.Qty), float64(f.Price)
	var fee *banexg.Fee
	if f.Fee != 0 {
		fee = &banexg.Fee{IsMaker: f.IsMaker, Currency: f.FeeAsset, Cost: math.Abs(float64(f.Fee))}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(f.Id), Symbol: market.Symbol, Side: side, Amount: amount, Price: price,
			Cost: float64(f.QuoteQty), Order: string(f.OrderId), Timestamp: f.Time, Maker: f.IsMaker, Fee: fee, Info: info},
		Average: price, Info: info,
	}
}

func parseSwapFill(market *banexg.Market, f *swapFill, info *banexg.Info) *banexg.MyTrade {
	amount, price := float64(f.Qty), float64(f.Price)
	maker := strings.EqualFold(f.Role, "maker")
	var fee *banexg.Fee
	if f.Fee != 0 {
		fee = &banexg.Fee{IsMaker: maker, Currency: f.FeeAsset, Cost: -float64(f.Fee)} // negative commission is paid
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(f.TradeId), Symbol: market.Symbol, Side: strings.ToLower(f.Side), Amount: amount, Price: price,
			Cost: float64(f.QuoteQty), Order: string(f.OrderId), Timestamp: utils.ParseTimeMs(f.Filled), Maker: maker, Fee: fee, Info: info},
		ClientID: f.ClientId, PosSide: strings.ToLower(f.PosSide), Average: price, Info: info,
	}
}
