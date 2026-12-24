package mexc

import (
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// maxSpotOrders is the page limit of spot allOrders/myTrades.
const maxSpotOrders = 1000

func (e *MEXC) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	if odType != banexg.OdTypeMarket && odType != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeNotSupport, "mexc supports market/limit orders, got: %s", odType)
	}
	supported := banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly
	if market.Spot {
		supported |= banexg.OrdCost
	} else {
		supported |= banexg.OrdReduceOnly | banexg.OrdPosSide
	}
	opts, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	if err = normTif(odType, opts); err != nil {
		return nil, err
	}
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	if err = banexg.CheckReduceSide(side, opts); err != nil {
		return nil, err
	}
	if market.Spot {
		send.Mark(opts.ClientOrderID)
		return e.createSpotOrder(market, odType, side, amount, price, opts, args)
	}
	send.Mark(opts.ClientOrderID)
	return e.createFutOrder(market, odType, side, amount, price, opts, args)
}

// normTif turns GTC into no time in force and rejects what mexc cannot express.
func normTif(odType string, o *banexg.OrderOpts) *errs.Error {
	switch o.TimeInForce {
	case banexg.TimeInForceGTC:
		o.TimeInForce = ""
	case "", banexg.TimeInForceIOC, banexg.TimeInForceFOK:
	default:
		return errs.NewMsg(banexg.TifCode(o.TimeInForce), "unsupported timeInForce for mexc: %s", o.TimeInForce)
	}
	if o.PostOnly && odType == banexg.OdTypeMarket {
		return errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
	}
	return nil
}

// spotOrderType resolves the spot `type`: LIMIT, MARKET, LIMIT_MAKER (post only), IMMEDIATE_OR_CANCEL, FILL_OR_KILL.
func spotOrderType(odType string, o *banexg.OrderOpts) string {
	switch {
	case odType == banexg.OdTypeMarket:
		return SpotTypeMarket
	case o.PostOnly:
		return SpotTypeLimitMaker
	case o.TimeInForce == banexg.TimeInForceIOC:
		return SpotTypeIOC
	case o.TimeInForce == banexg.TimeInForceFOK:
		return SpotTypeFOK
	}
	return SpotTypeLimit
}

// createSpotOrder places a spot order. Market buys are sized in quote currency (quoteOrderQty): pass params
// cost or a reference price; market sells and limit orders use quantity.
func (e *MEXC) createSpotOrder(market *banexg.Market, odType, side string, amount, price float64, opts *banexg.OrderOpts, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	typ := spotOrderType(odType, opts)
	args["symbol"], args["side"], args["type"] = market.ID, strings.ToUpper(side), typ
	var err *errs.Error
	if typ == SpotTypeMarket && side == banexg.OdSideBuy {
		cost := opts.Cost
		if cost <= 0 {
			cost = amount * price
		}
		if cost <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "mexc spot market buy needs params cost (quote amount) or a reference price")
		}
		if cost, err = e.PrecCost(market, cost); err != nil {
			return nil, err
		}
		args["quoteOrderQty"] = utils.FmtFloat(cost)
	} else {
		amt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["quantity"] = utils.FmtFloat(amt)
	}
	if typ != SpotTypeMarket {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = utils.FmtFloat(p)
	}
	if opts.ClientOrderID != "" {
		args["newClientOrderId"] = opts.ClientOrderID
	}
	o, info, err := banexg.RequestItem[SpotOrder](e.Exchange, "CreateOrder", MethodSpotPostOrder, args)
	if err != nil {
		return nil, err
	}
	return parseSpotOrder(e, o, info), nil
}

// futOrderSide returns the wire `side` (1 open long, 2 close short, 3 open short, 4 close long). A buy closes
// a short and a sell closes a long when reduceOnly is set or positionSide names the position being reduced.
func futOrderSide(side string, reduce bool, posSide string) int {
	buy := side == banexg.OdSideBuy
	if posSide == banexg.PosSideLong && !buy || posSide == banexg.PosSideShort && buy {
		reduce = true
	}
	switch {
	case buy && reduce:
		return FutSideCloseShort
	case buy:
		return FutSideOpenLong
	case reduce:
		return FutSideCloseLong
	}
	return FutSideOpenShort
}

// futVol converts a base-unit amount to a contract count.
func (e *MEXC) futVol(market *banexg.Market, amount float64) (float64, *errs.Error) {
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return 0, err
	}
	vol := math.Round(amt/banexg.SizeMul(market)*1e8) / 1e8
	if vol <= 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum order size (%v)", amount, market.Precision.Amount)
	}
	return vol, nil
}

func (e *MEXC) createFutOrder(market *banexg.Market, odType, side string, amount, price float64, opts *banexg.OrderOpts, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	vol, err := e.futVol(market, amount)
	if err != nil {
		return nil, err
	}
	typ := FutTypeLimit
	switch {
	case odType == banexg.OdTypeMarket:
		typ = FutTypeMarket
	case opts.PostOnly:
		typ = FutTypePostOnly
	case opts.TimeInForce == banexg.TimeInForceIOC:
		typ = FutTypeIOC
	case opts.TimeInForce == banexg.TimeInForceFOK:
		typ = FutTypeFOK
	}
	openType, err := futOpenType(utils.PopMapVal(args, banexg.ParamMarginMode, ""))
	if err != nil {
		return nil, err
	}
	if openType == FutOpenIsolated && args["leverage"] == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "mexc isolated futures orders require params leverage")
	}
	posSide := opts.PositionSide
	if posSide == "" || posSide == "net" {
		posSide = banexg.PosSideBoth
	}
	args["symbol"], args["vol"], args["type"], args["openType"] = market.ID, vol, typ, openType
	args["side"], args["sideType"] = futOrderSide(side, opts.ReduceOnly, posSide), side
	if posSide == banexg.PosSideLong || posSide == banexg.PosSideShort {
		args["positionType"] = posSide
	}
	if typ != FutTypeMarket {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["price"] = p
	}
	if opts.ClientOrderID != "" {
		args["externalOid"] = opts.ClientOrderID
	}
	res, _, err := banexg.RequestItem[struct {
		OrderId utils.Str `json:"orderId"`
		Ts      utils.Num `json:"ts"`
	}](e.Exchange, "CreateOrder", MethodFutPostOrder, args)
	if err != nil {
		return nil, err
	}
	od := &banexg.Order{
		ID: string(res.OrderId), ClientOrderID: opts.ClientOrderID, Timestamp: int64(res.Ts),
		Status: banexg.OdStatusOpen, Symbol: market.Symbol, Side: side, Price: price, Amount: amount, Remaining: amount,
		ReduceOnly: args["side"] == FutSideCloseShort || args["side"] == FutSideCloseLong,
		PostOnly:   typ == FutTypePostOnly, PositionSide: posSide,
	}
	od.Type, od.TimeInForce = futTypeOf(typ)
	return od, nil
}

// futOpenType maps a banexg margin mode (default cross) to the wire openType.
func futOpenType(mode string) (int, *errs.Error) {
	if mode == "" {
		return FutOpenCross, nil
	}
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return 0, err
	}
	if mode == banexg.MarginIsolated {
		return FutOpenIsolated, nil
	}
	return FutOpenCross, nil
}

// EditOrder amends the price and quantity of an open futures limit order; both are required by the exchange.
func (e *MEXC) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Spot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "mexc spot orders cannot be amended; cancel and recreate")
	}
	if orderId == "" || amount <= 0 || price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "mexc EditOrder needs orderId, amount and price")
	}
	if _, err = e.ParseOrderOpts(args, market, 0); err != nil {
		return nil, err
	}
	vol, err := e.futVol(market, amount)
	if err != nil {
		return nil, err
	}
	p, err := e.PrecPrice(market, price)
	if err != nil {
		return nil, err
	}
	id, err_ := strconv.ParseInt(orderId, 10, 64)
	if err_ != nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid mexc order id: %s", orderId)
	}
	args["orderId"], args["price"], args["vol"] = id, p, vol
	if _, err = e.RequestData("EditOrder", MethodFutPostChangeLimit, args); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: orderId, Symbol: market.Symbol, Side: side, Price: p, Amount: amount, Status: banexg.OdStatusOpen}, nil
}

func (e *MEXC) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id == "" && cid == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	if market.Spot {
		args["symbol"] = market.ID
		setOrderRef(args, id, cid)
		o, info, err := banexg.RequestItem[SpotOrder](e.Exchange, "CancelOrder", MethodSpotDelOrder, args)
		if err != nil {
			return nil, err
		}
		return parseSpotOrder(e, o, info), nil
	}
	od := &banexg.Order{ID: id, ClientOrderID: cid, Symbol: market.Symbol, Status: banexg.OdStatusCanceled}
	if id == "" {
		args["symbol"], args["externalOid"] = market.ID, cid
		if _, err = e.RequestData("CancelOrder", MethodFutPostCancelExt, args); err != nil {
			return nil, err
		}
		return od, nil
	}
	num, err_ := strconv.ParseInt(id, 10, 64)
	if err_ != nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid mexc order id: %s", id)
	}
	args[paramJsonBody] = []int64{num}
	rows, _, err := requestRows[struct {
		OrderId   utils.Str `json:"orderId"`
		ErrorCode utils.Num `json:"errorCode"`
		ErrorMsg  string    `json:"errorMsg"`
	}](e, "CancelOrder", MethodFutPostCancel, args)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.ErrorCode != 0 {
			return nil, newError(int(r.ErrorCode), r.ErrorMsg)
		}
	}
	return od, nil
}

// setOrderRef sets the spot order reference: orderId, or origClientOrderId when only a client id is known.
func setOrderRef(args map[string]interface{}, id, cid string) {
	if id != "" {
		args["orderId"] = id
	} else {
		args["origClientOrderId"] = cid
	}
}

func (e *MEXC) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id == "" && cid == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	if market.Spot {
		args["symbol"] = market.ID
		setOrderRef(args, id, cid)
		o, info, err := banexg.RequestItem[SpotOrder](e.Exchange, "FetchOrder", MethodSpotGetOrder, args)
		if err != nil {
			return nil, err
		}
		return parseSpotOrder(e, o, info), nil
	}
	method := MethodFutGetOrder
	if id != "" {
		args["orderId"] = id
	} else {
		method, args["symbol"], args["external_oid"] = MethodFutGetOrderExt, market.ID, cid
	}
	o, info, err := banexg.RequestItem[FutOrder](e.Exchange, "FetchOrder", method, args)
	if err != nil {
		return nil, err
	}
	return parseFutOrder(e, o, info, market), nil
}

// orderQuery resolves the market (optional) and market type of an order listing.
func (e *MEXC) orderQuery(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, string, *errs.Error) {
	var args map[string]interface{}
	if symbol != "" {
		args, market, err := e.LoadArgsMarket(symbol, params)
		if err != nil {
			return nil, nil, "", err
		}
		return args, market, market.Type, nil
	}
	args = utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	return args, nil, marketType, err
}

// FetchOpenOrders lists open orders. Spot: /openOrders; futures: all open orders are paged and filtered by symbol.
func (e *MEXC) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, params)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	if marketType == banexg.MarketSpot {
		if market != nil {
			args["symbol"] = market.ID
		}
		items, infos, err := requestRows[SpotOrder](e, "FetchOpenOrders", MethodSpotGetOpenOrders, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSpotOrder(e, it, infos[i]))
		}
	} else if res, err = e.pageFutOrders(MethodFutGetOpenOrders, "FetchOpenOrders", marketType, market, args, 0); err != nil {
		return nil, err
	}
	return banexg.ClipOrdersSince(res, since, limit), nil
}

// timeRange sets the exchange start/end time fields from since and params until (milliseconds).
func timeRange(args map[string]interface{}, since int64, startKey, endKey string) {
	if since > 0 {
		args[startKey] = since
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args[endKey] = until
	}
}

// FetchOrders lists orders of a symbol (required): spot allOrders (default last 24h, at most 7 days per query);
// futures history_orders (all states unless params states is set).
func (e *MEXC) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for mexc FetchOrders")
	}
	args, market, _, err := e.orderQuery(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	if market.Spot {
		timeRange(args, since, "startTime", "endTime")
		if limit > 0 {
			args["limit"] = min(limit, maxSpotOrders)
		}
		items, infos, err := requestRows[SpotOrder](e, "FetchOrders", MethodSpotGetAllOrders, args)
		if err != nil {
			return nil, err
		}
		res := make([]*banexg.Order, len(items))
		for i, it := range items {
			res[i] = parseSpotOrder(e, it, infos[i])
		}
		return res, nil
	}
	if _, ok := args["states"]; !ok {
		args["states"] = "1,2,3,4,5"
	}
	timeRange(args, since, "start_time", "end_time")
	return e.pageFutOrders(MethodFutGetHistOrders, "FetchOrders", market.Type, market, args, limit)
}

// pageFut reads a futures listing page by page (page_num/page_size) until a short page, done, or maxPages.
func pageFut[T any](e *MEXC, caller, method string, args map[string]interface{}, add func(*T, *banexg.Info), done func() bool) *errs.Error {
	args["page_size"] = pageSize
	for page := 1; page <= maxPages; page++ {
		args["page_num"] = page
		items, infos, err := requestRows[T](e, caller, method, args)
		if err != nil {
			return err
		}
		for i, it := range items {
			add(it, infos[i])
		}
		if len(items) < pageSize || done() {
			break
		}
	}
	return nil
}

// pageFutOrders reads futures orders until want orders (0: all), keeping those of market when given.
func (e *MEXC) pageFutOrders(method, caller, marketType string, market *banexg.Market, args map[string]interface{}, want int) ([]*banexg.Order, *errs.Error) {
	var res []*banexg.Order
	err := pageFut(e, caller, method, args, func(it *FutOrder, info *banexg.Info) {
		if market == nil || it.Symbol == market.ID {
			res = append(res, parseFutOrder(e, it, info, e.MarketByID(it.Symbol, marketType)))
		}
	}, func() bool { return want > 0 && len(res) >= want })
	if err != nil {
		return nil, err
	}
	if want > 0 && len(res) > want {
		res = res[:want]
	}
	return res, nil
}

// spotOrderKind maps a spot order type to the banexg type, time in force and post-only flag.
func spotOrderKind(typ string) (odType, tif string, postOnly bool) {
	switch typ {
	case SpotTypeMarket:
		return banexg.OdTypeMarket, "", false
	case SpotTypeLimitMaker:
		return banexg.OdTypeLimit, banexg.TimeInForceGTC, true
	case SpotTypeIOC:
		return banexg.OdTypeLimit, banexg.TimeInForceIOC, false
	case SpotTypeFOK:
		return banexg.OdTypeLimit, banexg.TimeInForceFOK, false
	}
	return banexg.OdTypeLimit, banexg.TimeInForceGTC, false
}

// futTypeOf maps a futures order type to the banexg type and time in force.
func futTypeOf(typ int) (odType, tif string) {
	switch typ {
	case FutTypeMarket:
		return banexg.OdTypeMarket, ""
	case FutTypePostOnly:
		return banexg.OdTypeLimit, banexg.TimeInForceGTC
	case FutTypeIOC:
		return banexg.OdTypeLimit, banexg.TimeInForceIOC
	case FutTypeFOK:
		return banexg.OdTypeLimit, banexg.TimeInForceFOK
	}
	return banexg.OdTypeLimit, banexg.TimeInForceGTC
}

func parseSpotOrder(e *MEXC, o *SpotOrder, info *banexg.Info) *banexg.Order {
	symbol := e.SymbolByID(o.Symbol, banexg.MarketSpot)
	amount, filled := float64(max(o.OrigQty, o.Qty)), float64(o.ExecutedQty)
	cost := float64(max(o.CumulativeQuoteQty, o.CummulativeQuote))
	if amount == 0 { // market buys sized by quoteOrderQty report no base quantity
		amount = filled
	}
	status := banexg.OdStatusOpen
	switch o.Status {
	case "FILLED":
		status = banexg.OdStatusFilled
	case "CANCELED", "PARTIALLY_CANCELED":
		status = banexg.OdStatusCanceled
	case "PARTIALLY_FILLED":
		status = banexg.OdStatusPartFilled
	default:
		if filled > 0 {
			status = banexg.OdStatusPartFilled
		}
	}
	avg := 0.0
	if filled > 0 {
		avg = cost / filled
	}
	cid := o.OrigClientOrderId // the cancel response's clientOrderId is a new id for the cancel itself
	if cid == "" {
		cid = o.ClientOrderId
	}
	ts := int64(o.Time)
	if ts == 0 {
		ts = int64(o.TransactTime)
	}
	odType, tif, postOnly := spotOrderKind(o.Type)
	if o.TimeInForce != "" && tif != "" {
		tif = o.TimeInForce
	}
	return &banexg.Order{
		Info:                info,
		ID:                  string(o.OrderId),
		ClientOrderID:       string(cid),
		Timestamp:           ts,
		LastUpdateTimestamp: int64(o.UpdateTime),
		Status:              status,
		Symbol:              symbol,
		Type:                odType,
		TimeInForce:         tif,
		Side:                strings.ToLower(o.Side),
		Price:               float64(o.Price),
		Average:             avg,
		Amount:              amount,
		Filled:              filled,
		Remaining:           math.Max(amount-filled, 0),
		Cost:                cost,
		PostOnly:            postOnly,
	}
}

func parseFutOrder(e *MEXC, o *FutOrder, info *banexg.Info, market *banexg.Market) *banexg.Order {
	symbol, mul := o.Symbol, banexg.SizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	vol, deal := float64(o.Vol), float64(o.DealVol)
	status := banexg.OdStatusOpen
	switch o.State {
	case 3:
		status = banexg.OdStatusFilled
	case 4:
		status = banexg.OdStatusCanceled
	case 5:
		status = banexg.OdStatusRejected
	default:
		if deal > 0 {
			status = banexg.OdStatusPartFilled
		}
	}
	buy := o.Side == FutSideOpenLong || o.Side == FutSideCloseShort
	side, posSide := banexg.OdSideSell, banexg.PosSideShort
	if buy {
		side = banexg.OdSideBuy
	}
	if o.Side == FutSideOpenLong || o.Side == FutSideCloseLong {
		posSide = banexg.PosSideLong
	}
	if o.PositionMode == 2 {
		posSide = banexg.PosSideBoth
	}
	filled := deal * mul
	cost := banexg.FillCost(market, filled, float64(o.DealAvgPrice))
	var fee *banexg.Fee
	if f := float64(o.TakerFee + o.MakerFee); f != 0 {
		fee = &banexg.Fee{Currency: e.SafeCurrencyCode(o.FeeCurrency), Cost: f}
	}
	odType, tif := futTypeOf(o.OrderType)
	return &banexg.Order{
		Info:                info,
		ID:                  string(o.OrderId),
		ClientOrderID:       string(o.ExternalOid),
		Timestamp:           int64(o.CreateTime),
		LastUpdateTimestamp: int64(o.UpdateTime),
		Status:              status,
		Symbol:              symbol,
		Type:                odType,
		TimeInForce:         tif,
		PositionSide:        posSide,
		Side:                side,
		Price:               float64(o.Price),
		Average:             float64(o.DealAvgPrice),
		Amount:              vol * mul,
		Filled:              filled,
		Remaining:           math.Max(vol-deal, 0) * mul,
		Cost:                cost,
		PostOnly:            o.OrderType == FutTypePostOnly,
		ReduceOnly:          o.Side == FutSideCloseShort || o.Side == FutSideCloseLong,
		Fee:                 fee,
	}
}

var _ banexg.MyTradesFetcher = (*MEXC)(nil)

// FetchMyTrades returns account fills (symbol required). Spot reads /myTrades (only the last month, at most
// 1000 rows); futures read order_deals/v3 paged by page_num.
func (e *MEXC) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for mexc FetchMyTrades")
	}
	args, market, _, err := e.orderQuery(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	var res []*banexg.MyTrade
	if market.Spot {
		timeRange(args, since, "startTime", "endTime")
		if limit > 0 {
			args["limit"] = min(limit, maxSpotOrders)
		}
		items, infos, err := requestRows[SpotMyTrade](e, banexg.ApiFetchMyTrades, MethodSpotGetMyTrades, args)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseSpotMyTrade(e, it, infos[i], market))
		}
		return res, nil
	}
	timeRange(args, since, "start_time", "end_time")
	err = pageFut(e, banexg.ApiFetchMyTrades, MethodFutGetDeals, args, func(it *FutDeal, info *banexg.Info) {
		res = append(res, parseFutDeal(e, it, info, market))
	}, func() bool { return limit > 0 && len(res) >= limit })
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

func parseSpotMyTrade(e *MEXC, t *SpotMyTrade, info *banexg.Info, market *banexg.Market) *banexg.MyTrade {
	side := banexg.OdSideSell
	if t.IsBuyer {
		side = banexg.OdSideBuy
	}
	var fee *banexg.Fee
	if t.Commission != 0 {
		fee = &banexg.Fee{IsMaker: t.IsMaker, Currency: e.SafeCurrencyCode(t.CommissionAsset), Cost: float64(t.Commission)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(t.Id), Symbol: market.Symbol, Side: side, Amount: float64(t.Qty), Price: float64(t.Price),
			Cost: float64(t.QuoteQty), Order: string(t.OrderId), Timestamp: int64(t.Time), Maker: t.IsMaker, Fee: fee, Info: info},
		ClientID: string(t.ClientOrderId), Average: float64(t.Price), Info: info,
	}
}

func parseFutDeal(e *MEXC, d *FutDeal, info *banexg.Info, market *banexg.Market) *banexg.MyTrade {
	side := banexg.OdSideSell
	if d.Side == FutSideOpenLong || d.Side == FutSideCloseShort {
		side = banexg.OdSideBuy
	}
	amount, cost := futAmountCost(market, float64(d.Vol), float64(d.Price))
	maker := !d.Taker && !d.IsTaker
	var fee *banexg.Fee
	if d.Fee != 0 {
		fee = &banexg.Fee{IsMaker: maker, Currency: e.SafeCurrencyCode(d.FeeCurrency), Cost: float64(d.Fee)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(d.Id), Symbol: market.Symbol, Side: side, Amount: amount, Price: float64(d.Price), Cost: cost,
			Order: string(d.OrderId), Timestamp: int64(d.Timestamp), Maker: maker, Fee: fee, Info: info},
		Average:    float64(d.Price),
		ReduceOnly: d.Side == FutSideCloseShort || d.Side == FutSideCloseLong,
		Info:       info,
	}
}
