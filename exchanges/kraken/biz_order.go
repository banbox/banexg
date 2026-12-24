package kraken

import (
	"cmp"
	"encoding/json"
	"math"
	"sort"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const closedPageSize = 50 // ClosedOrders returns 50 results per call

// orderMods are the order modifiers shared by Spot and Futures, resolved from the standard options.
type orderMods struct {
	postOnly   bool
	tif        string  // "", GTC or IOC
	trigger    float64 // stop-loss/trigger price
	takeProfit float64
	reduceOnly bool
	clientID   string
}

// orderModsOf checks the order type and options and returns the modifiers and whether the order executes at market.
func orderModsOf(odType string, o *banexg.OrderOpts) (*orderMods, bool, *errs.Error) {
	market := banexg.IsMarketOrder(odType)
	switch odType {
	case banexg.OdTypeMarket, banexg.OdTypeLimit, banexg.OdTypeStopMarket, banexg.OdTypeTakeProfitMarket,
		banexg.OdTypeStopLimit, banexg.OdTypeTakeProfitLimit:
	default:
		return nil, false, errs.NewMsg(errs.CodeNotSupport, "kraken does not support order type %s", odType)
	}
	m := &orderMods{postOnly: o.PostOnly, tif: o.TimeInForce, reduceOnly: o.ReduceOnly, clientID: o.ClientOrderID}
	price, isTP, err := o.OneTrigger(odType)
	if err != nil {
		return nil, false, err
	}
	if isTP {
		m.takeProfit = price
	} else {
		m.trigger = price
	}
	switch m.tif {
	case "", spotTifGTC, spotTifIOC:
	default:
		return nil, false, errs.NewMsg(banexg.TifCode(m.tif), "kraken does not support timeInForce %s", m.tif)
	}
	switch {
	case market && m.postOnly:
		return nil, false, errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
	}
	return m, market, nil
}

func (e *Kraken) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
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
	supported := banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdReduceOnly | banexg.OrdTrigger | banexg.OrdSLTP
	if market.Spot {
		supported |= banexg.OrdCost
	} else {
		supported |= banexg.OrdTriggerBy
	}
	if err = banexg.RejectRenamed(args, "triggerSignal", banexg.ParamTriggerBy); err != nil {
		return nil, err
	}
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	mods, atMarket, err := orderModsOf(odType, opts)
	if err != nil {
		return nil, err
	}
	if market.Spot {
		send.Mark(opts.ClientOrderID)
		return e.createSpotOrder(market, atMarket, side, amount, price, opts.Cost, mods, args)
	}
	send.Mark(opts.ClientOrderID)
	return e.createFutOrder(market, atMarket, side, amount, price, opts.TriggerBy, mods, args)
}

func (e *Kraken) precPrices(market *banexg.Market, prices ...float64) ([]string, *errs.Error) {
	res := make([]string, len(prices))
	for i, p := range prices {
		if p <= 0 {
			continue
		}
		v, err := e.PrecPrice(market, p)
		if err != nil {
			return nil, err
		}
		res[i] = utils.FmtFloat(v)
	}
	return res, nil
}

// spotOrderType picks the Spot ordertype: trigger orders use stop-loss / take-profit (-limit when a limit price is given).
func spotOrderType(atMarket bool, opts *orderMods) string {
	base := spotLimit
	switch {
	case opts.trigger != 0:
		base = "stop-loss"
	case opts.takeProfit != 0:
		base = "take-profit"
	case atMarket:
		return spotMarket
	default:
		return spotLimit
	}
	if atMarket {
		return base
	}
	return base + "-limit"
}

func (e *Kraken) createSpotOrder(market *banexg.Market, atMarket bool, side string, amount, price, cost float64, opts *orderMods, body map[string]interface{}) (*banexg.Order, *errs.Error) {
	ordertype := spotOrderType(atMarket, opts)
	var flags []string
	vol := amount
	if ordertype == spotMarket && side == banexg.OdSideBuy && cost > 0 {
		flags, vol = append(flags, spotFlagViqc), cost // volume in quote currency
	} else {
		var err *errs.Error
		if vol, err = e.PrecAmount(market, amount); err != nil {
			return nil, err
		}
	}
	body["pair"], body["type"], body["ordertype"], body["volume"] = market.ID, side, ordertype, utils.FmtFloat(vol)
	trig := opts.trigger + opts.takeProfit
	switch {
	case trig != 0: // price is the trigger, price2 the limit price
		ps, err := e.precPrices(market, trig, price)
		if err != nil {
			return nil, err
		}
		body["price"] = ps[0]
		if ps[1] != "" && strings.HasSuffix(ordertype, "-limit") {
			body["price2"] = ps[1]
		}
	case ordertype == spotLimit:
		ps, err := e.precPrices(market, price)
		if err != nil {
			return nil, err
		}
		if ps[0] == "" {
			return nil, errs.NewMsg(errs.CodeParamRequired, "limit order needs a price")
		}
		body["price"] = ps[0]
	}
	if opts.postOnly {
		flags = append(flags, spotFlagPost)
	}
	if len(flags) > 0 {
		body["oflags"] = strings.Join(flags, ",")
	}
	if opts.tif == spotTifIOC || opts.tif == spotTifGTC {
		body["timeinforce"] = opts.tif
	}
	if opts.reduceOnly {
		body["reduce_only"] = true
	}
	if opts.clientID != "" {
		body["cl_ord_id"] = opts.clientID
	}
	rsp, err := requestTo[struct {
		Txid  []string `json:"txid"`
		Descr struct {
			Order string `json:"order"`
		} `json:"descr"`
	}](e, "CreateOrder", MethodSpotAddOrder, body)
	if err != nil {
		return nil, err
	}
	if len(rsp.Txid) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "kraken AddOrder returned no txid")
	}
	od := &banexg.Order{
		ID:            rsp.Txid[0],
		ClientOrderID: opts.clientID,
		Timestamp:     e.MilliSeconds(),
		Status:        banexg.OdStatusOpen,
		Symbol:        market.Symbol,
		Type:          mapSpotOrderType(ordertype),
		Side:          side,
		PostOnly:      opts.postOnly,
		ReduceOnly:    opts.reduceOnly,
		Amount:        vol,
		Remaining:     vol,
		Info:          banexg.InfoOf(map[string]interface{}{"descr": rsp.Descr.Order}),
	}
	od.Price, _ = parseFloat(body["price"])
	if trig != 0 {
		od.TriggerPrice = od.Price
		od.Price, _ = parseFloat(body["price2"])
	}
	return od, nil
}

func (e *Kraken) createFutOrder(market *banexg.Market, atMarket bool, side string, amount, price float64, triggerBy string, opts *orderMods, body map[string]interface{}) (*banexg.Order, *errs.Error) {
	if (opts.trigger != 0 || opts.takeProfit != 0) && (opts.postOnly || opts.tif == spotTifIOC) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "kraken futures trigger orders take no postOnly or IOC")
	}
	size, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum order size (%v)", amount, market.Precision.Amount)
	}
	limit := price
	orderType := futLmt
	switch {
	case opts.trigger != 0:
		orderType = futStp
	case opts.takeProfit != 0:
		orderType = futTakeProfit
	case atMarket:
		orderType = futMkt
	case opts.postOnly:
		orderType = futPost
	case opts.tif == spotTifIOC:
		orderType = futIoc
	}
	if atMarket {
		limit = 0 // market and trigger market orders carry no limit price
	}
	trig := opts.trigger + opts.takeProfit
	signal, err := banexg.PopTriggerBy(map[string]interface{}{banexg.ParamTriggerBy: triggerBy}, triggerSignals)
	if err != nil {
		return nil, err
	}
	signal = cmp.Or(signal, futDefaultTick)
	ps, err := e.precPrices(market, limit, trig)
	if err != nil {
		return nil, err
	}
	body["orderType"], body["symbol"], body["side"], body["size"] = orderType, market.ID, side, utils.FmtFloat(size)
	if orderType != futMkt && ps[0] == "" && trig == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "%s order needs a price", orderType)
	}
	if ps[0] != "" {
		body["limitPrice"] = ps[0]
	}
	if trig != 0 {
		body["stopPrice"], body["triggerSignal"] = ps[1], signal
	}
	if opts.reduceOnly {
		body["reduceOnly"] = true
	}
	if opts.clientID != "" {
		body["cliOrdId"] = opts.clientID
	}
	var rsp struct {
		SendStatus futSendStatus `json:"sendStatus"`
	}
	raw, err := e.RequestData("CreateOrder", MethodFutSendOrder, body)
	if err != nil {
		return nil, err
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	st := &rsp.SendStatus
	if err = checkFutStatus(st.Status, "placed", "partiallyFilled", "filled"); err != nil {
		return nil, err
	}
	od := &banexg.Order{
		ID:            st.OrderId,
		ClientOrderID: opts.clientID,
		Timestamp:     utils.ParseTimeMs(st.ReceivedTime),
		Status:        banexg.OdStatusOpen,
		Symbol:        market.Symbol,
		Type:          mapFutOrderType(orderType),
		PositionSide:  banexg.PosSideBoth, // futures are net positions
		Side:          side,
		Amount:        size,
		PostOnly:      orderType == futPost,
		ReduceOnly:    opts.reduceOnly,
		Info:          banexg.InfoOf(map[string]interface{}{"status": st.Status}),
	}
	od.Price, _ = parseFloat(body["limitPrice"])
	od.TriggerPrice, _ = parseFloat(body["stopPrice"])
	var cost float64
	for _, ev := range st.OrderEvents { // market/crossing orders report their immediate executions
		if ev.Type == "EXECUTION" {
			od.Filled += float64(ev.Amount)
			cost += float64(ev.Amount * ev.Price)
		}
	}
	if od.Filled > 0 {
		od.Cost, od.Average = cost, cost/od.Filled
		od.Status = banexg.OdStatusPartFilled
		if od.Filled >= size {
			od.Status = banexg.OdStatusFilled
		}
	}
	od.Remaining = math.Max(size-od.Filled, 0)
	return od, nil
}

type futSendStatus struct {
	OrderId      string `json:"order_id"`
	Status       string `json:"status"`
	ReceivedTime string `json:"receivedTime"`
	OrderEvents  []struct {
		Type   string    `json:"type"`
		Amount utils.Num `json:"amount"`
		Price  utils.Num `json:"price"`
	} `json:"orderEvents"`
}

func parseFloat(v interface{}) (float64, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	var n utils.Num
	err := n.UnmarshalJSON([]byte(s))
	return float64(n), err == nil
}

// EditOrder amends a Spot order in place (AmendOrder keeps the order id and queue priority) or edits a futures order.
func (e *Kraken) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if err = banexg.RejectRenamed(args, "triggerSignal", banexg.ParamTriggerBy); err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	cid, trigger := opts.ClientOrderID, opts.TriggerPrice
	if orderId == "" && cid == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	ps, err := e.precPrices(market, price, trigger)
	if err != nil {
		return nil, err
	}
	size := 0.0
	if amount > 0 {
		if size, err = e.PrecAmount(market, amount); err != nil {
			return nil, err
		}
	}
	if market.Spot {
		args["txid"], args["cl_ord_id"] = orderId, cid
		args["order_qty"], args["limit_price"], args["trigger_price"] = utils.FmtFloat(size), ps[0], ps[1]
		for _, k := range []string{"txid", "cl_ord_id", "order_qty", "limit_price", "trigger_price"} {
			if v := args[k]; v == "" || v == "0" {
				delete(args, k)
			}
		}
		if _, err = e.RequestData("EditOrder", MethodSpotAmendOrder, args); err != nil {
			return nil, err
		}
		if orderId == "" {
			return &banexg.Order{ClientOrderID: cid, Symbol: market.Symbol, Status: banexg.OdStatusOpen}, nil
		}
		return e.FetchOrder(symbol, orderId, banexg.AccParams(args, banexg.ParamMarket, market.Type))
	}
	args["orderId"], args["cliOrdId"] = orderId, cid
	if size > 0 {
		args["size"] = utils.FmtFloat(size)
	}
	args["limitPrice"], args["stopPrice"] = ps[0], ps[1]
	for _, k := range []string{"orderId", "cliOrdId", "limitPrice", "stopPrice"} {
		if args[k] == "" {
			delete(args, k)
		}
	}
	var rsp struct {
		EditStatus struct {
			Status  string `json:"status"`
			OrderId string `json:"orderId"`
		} `json:"editStatus"`
	}
	raw, err := e.RequestData("EditOrder", MethodFutEditOrder, args)
	if err != nil {
		return nil, err
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	if err = checkFutStatus(rsp.EditStatus.Status, "edited"); err != nil {
		return nil, err
	}
	od := &banexg.Order{ID: orderId, ClientOrderID: cid, Symbol: market.Symbol, Status: banexg.OdStatusOpen,
		Side: strings.ToLower(side), Price: price, Amount: size}
	return od, nil
}

func (e *Kraken) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if id == "" && cid == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	od := &banexg.Order{ID: id, ClientOrderID: cid, Symbol: market.Symbol, Status: banexg.OdStatusCanceled}
	if market.Spot {
		args["txid"], args["cl_ord_id"] = id, cid
		for _, k := range []string{"txid", "cl_ord_id"} {
			if args[k] == "" {
				delete(args, k)
			}
		}
		_, err = e.RequestData("CancelOrder", MethodSpotCancelOrder, args)
		return od, err
	}
	args["order_id"], args["cliOrdId"] = id, cid
	for _, k := range []string{"order_id", "cliOrdId"} {
		if args[k] == "" {
			delete(args, k)
		}
	}
	var rsp struct {
		CancelStatus struct {
			Status string `json:"status"`
		} `json:"cancelStatus"`
	}
	raw, err := e.RequestData("CancelOrder", MethodFutCancelOrder, args)
	if err != nil {
		return nil, err
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	return od, checkFutStatus(rsp.CancelStatus.Status, "cancelled")
}

// FetchOrder queries one order by id. Futures only knows open orders and orders finished in the last 5 seconds.
func (e *Kraken) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	if market.Spot {
		if id == "" {
			return nil, errs.NewMsg(errs.CodeParamRequired, "order id required for kraken spot FetchOrder")
		}
		args["txid"] = id
		raw, err := e.RequestData("FetchOrder", MethodSpotQueryOrders, args)
		if err != nil {
			return nil, err
		}
		items, infos, err := decodeMap[SpotOrder](raw)
		if err != nil {
			return nil, err
		}
		for txid, o := range items {
			return parseSpotOrder(e, txid, o, infos[txid]), nil
		}
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order not found: %s", id)
	}
	if id != "" {
		args["orderIds"] = []string{id}
	} else if cid != "" {
		args["cliOrdIds"] = []string{cid}
	} else {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	rsp, err := requestTo[struct {
		Orders []FutOrderStatus `json:"orders"`
	}](e, "FetchOrder", MethodFutOrderStatus, args)
	if err != nil {
		return nil, err
	}
	if len(rsp.Orders) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order not found or already finished more than 5 seconds ago: %s", id+cid)
	}
	return parseFutOrderStatus(e, &rsp.Orders[0]), nil
}

// FetchOpenOrders lists open orders of one symbol or of all symbols (Spot: OpenOrders; Futures: openorders).
func (e *Kraken) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, marketType, market, err := e.orderQuery(symbol, params)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	if marketType == banexg.MarketSpot {
		raw, err := e.RequestData("FetchOpenOrders", MethodSpotOpenOrders, args)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Open json.RawMessage `json:"open"`
		}
		if err = utils.UnmarshalTo(raw, &rsp); err != nil {
			return nil, err
		}
		items, infos, err := decodeMap[SpotOrder](rsp.Open)
		if err != nil {
			return nil, err
		}
		for txid, o := range items {
			res = append(res, parseSpotOrder(e, txid, o, infos[txid]))
		}
	} else {
		rsp, err := requestTo[struct {
			OpenOrders []FutOpenOrder `json:"openOrders"`
		}](e, "FetchOpenOrders", MethodFutOpenOrders, args)
		if err != nil {
			return nil, err
		}
		for i := range rsp.OpenOrders {
			res = append(res, parseFutOpenOrder(e, &rsp.OpenOrders[i]))
		}
	}
	return trimOrders(res, market, since, limit), nil
}

// FetchOrders lists closed Spot orders (newest pages first, returned in ascending time order). The API cannot
// filter by pair, so a symbol filter is applied client side and paging stops after maxPages pages.
func (e *Kraken) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, marketType, market, err := e.orderQuery(symbol, params)
	if err != nil {
		return nil, err
	}
	if marketType != banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "kraken futures has no order history endpoint")
	}
	if limit <= 0 {
		limit = closedPageSize
	}
	if since > 0 {
		args["start"] = since / 1000
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["end"] = until / 1000
	}
	const maxPages = 20
	var res []*banexg.Order
	for page := 0; page < maxPages; page++ {
		args["ofs"] = page * closedPageSize
		raw, err := e.RequestData("FetchOrders", MethodSpotClosedOrder, args)
		if err != nil {
			return nil, err
		}
		var rsp struct {
			Closed json.RawMessage `json:"closed"`
			Count  int             `json:"count"`
		}
		if err = utils.UnmarshalTo(raw, &rsp); err != nil {
			return nil, err
		}
		items, infos, err := decodeMap[SpotOrder](rsp.Closed)
		if err != nil {
			return nil, err
		}
		for txid, o := range items {
			res = append(res, parseSpotOrder(e, txid, o, infos[txid]))
		}
		res = trimOrders(res, market, since, 0)
		if len(items) < closedPageSize || len(res) >= limit || (page+1)*closedPageSize >= rsp.Count {
			break
		}
	}
	return trimOrders(res, nil, 0, limit), nil
}

// orderQuery resolves the market type and optional market of an order listing.
func (e *Kraken) orderQuery(symbol string, params map[string]interface{}) (map[string]interface{}, string, *banexg.Market, *errs.Error) {
	args := utils.SafeParams(params)
	if symbol != "" {
		args, market, err := e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, "", nil, err
		}
		return args, market.Type, market, nil
	}
	marketType, _, err := e.LoadArgsMarketType(args)
	return args, marketType, nil, err
}

// trimOrders keeps orders of market (when set) created at or after since, sorted ascending, limited to the newest limit.
func trimOrders(orders []*banexg.Order, market *banexg.Market, since int64, limit int) []*banexg.Order {
	res := orders[:0]
	for _, o := range orders {
		if (market == nil || o.Symbol == market.Symbol) && o.Timestamp >= since {
			res = append(res, o)
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	if limit > 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res
}

// spotOrderTypes maps the Spot ordertype values that differ from banexg's.
var spotOrderTypes = map[string]string{"stop-loss": banexg.OdTypeStopMarket, "stop-loss-limit": banexg.OdTypeStopLimit,
	"take-profit": banexg.OdTypeTakeProfitMarket, "trailing-stop": banexg.OdTypeTrailingStopMarket}

func mapSpotOrderType(ordertype string) string {
	if t, ok := spotOrderTypes[ordertype]; ok {
		return t
	}
	return strings.ReplaceAll(ordertype, "-", "_")
}

func mapFutOrderType(t string) string {
	switch strings.ToLower(t) {
	case futMkt:
		return banexg.OdTypeMarket
	case futStp, "stop": // "stop" in the websocket feed
		return banexg.OdTypeStopLimit
	case futTakeProfit:
		return banexg.OdTypeTakeProfitMarket
	}
	return banexg.OdTypeLimit // lmt, ioc, post
}

func parseSpotOrder(e *Kraken, txid string, o *SpotOrder, info *banexg.Info) *banexg.Order {
	m := e.marketByID(o.Descr.Pair, banexg.MarketSpot)
	symbol := o.Descr.Pair
	var quote, base string
	if m != nil {
		symbol, quote, base = m.Symbol, m.Quote, m.Base
	}
	postOnly := strings.Contains(o.Oflags, spotFlagPost)
	vol, filled := float64(o.Vol), float64(o.VolExec)
	status := banexg.OdStatusOpen
	switch o.Status {
	case "closed":
		status = banexg.OdStatusFilled
	case "canceled":
		status = banexg.OdStatusCanceled
	case "expired":
		status = banexg.OdStatusExpired
	default: // pending, open
		if filled > 0 {
			status = banexg.OdStatusPartFilled
		}
	}
	od := &banexg.Order{
		Info:          info,
		ID:            txid,
		ClientOrderID: o.ClOrdId,
		Timestamp:     secToMs(o.Opentm),
		Status:        status,
		Symbol:        symbol,
		Type:          mapSpotOrderType(o.Descr.Ordertype),
		Side:          o.Descr.Type,
		Price:         float64(o.Descr.Price),
		Average:       float64(o.Price),
		Amount:        vol,
		Filled:        filled,
		Remaining:     math.Max(vol-filled, 0),
		Cost:          float64(o.Cost),
		PostOnly:      postOnly,
	}
	if o.Closetm > 0 {
		od.LastUpdateTimestamp = secToMs(o.Closetm)
	}
	if strings.Contains(o.Descr.Ordertype, "stop-loss") || strings.Contains(o.Descr.Ordertype, "take-profit") {
		od.TriggerPrice, od.Price = float64(o.Descr.Price), float64(o.Descr.Price2) // price2 is the limit price
	}
	if status == banexg.OdStatusFilled || status == banexg.OdStatusCanceled || status == banexg.OdStatusExpired {
		od.Remaining = 0
		if status != banexg.OdStatusFilled {
			od.Remaining = math.Max(vol-filled, 0)
		}
	}
	if o.Fee > 0 {
		cur := quote
		if strings.Contains(o.Oflags, spotFlagFcib) {
			cur = base
		}
		od.Fee = &banexg.Fee{Currency: cur, Cost: float64(o.Fee)}
	}
	return od
}

func parseFutOpenOrder(e *Kraken, o *FutOpenOrder) *banexg.Order {
	status := banexg.OdStatusOpen
	if o.FilledSize > 0 {
		status = banexg.OdStatusPartFilled
	}
	od := &banexg.Order{
		ID:                  o.OrderId,
		ClientOrderID:       o.CliOrdId,
		Timestamp:           utils.ParseTimeMs(o.ReceivedTime),
		LastUpdateTimestamp: utils.ParseTimeMs(o.LastUpdateTime),
		Status:              status,
		Symbol:              e.symbolOfID(o.Symbol, banexg.MarketLinear),
		Type:                mapFutOrderType(o.OrderType),
		PositionSide:        banexg.PosSideBoth,
		Side:                o.Side,
		Price:               float64(o.LimitPrice),
		Amount:              float64(o.UnfilledSize + o.FilledSize),
		Filled:              float64(o.FilledSize),
		Remaining:           float64(o.UnfilledSize),
		PostOnly:            strings.ToLower(o.OrderType) == futPost,
		ReduceOnly:          o.ReduceOnly,
	}
	if o.StopPrice > 0 {
		od.TriggerPrice = float64(o.StopPrice)
	}
	return od
}

func parseFutOrderStatus(e *Kraken, s *FutOrderStatus) *banexg.Order {
	o := &s.Order
	amount, filled := float64(o.Quantity), float64(o.Filled)
	status := banexg.OdStatusOpen
	switch s.Status {
	case "FULLY_EXECUTED":
		status, amount = banexg.OdStatusFilled, math.Max(amount, filled)
	case "CANCELLED":
		status = banexg.OdStatusCanceled
	case "REJECTED", "TRIGGER_ACTIVATION_FAILURE":
		status = banexg.OdStatusRejected
	default: // ENTERED_BOOK, TRIGGER_PLACED
		if filled > 0 {
			status = banexg.OdStatusPartFilled
		}
	}
	od := &banexg.Order{
		ID:                  o.OrderId,
		ClientOrderID:       o.CliOrdId,
		Timestamp:           utils.ParseTimeMs(o.Timestamp),
		LastUpdateTimestamp: utils.ParseTimeMs(o.LastUpdateTimestamp),
		Status:              status,
		Symbol:              e.symbolOfID(o.Symbol, banexg.MarketLinear),
		Type:                banexg.OdTypeLimit,
		PositionSide:        banexg.PosSideBoth,
		Side:                o.Side,
		Price:               float64(o.LimitPrice),
		Amount:              amount,
		Filled:              filled,
		Remaining:           math.Max(amount-filled, 0),
		ReduceOnly:          o.ReduceOnly,
	}
	if o.StopPrice > 0 {
		od.TriggerPrice = float64(o.StopPrice)
	}
	if status == banexg.OdStatusFilled {
		od.Remaining = 0
	}
	return od
}
