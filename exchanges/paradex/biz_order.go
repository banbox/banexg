package paradex

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const historyScan = 1000 // orders scanned when FetchOrder has to look in the history

// orderTypes maps (trigger kind, is market) to the API order type.
var orderTypes = map[string][2]string{
	"":                          {"LIMIT", "MARKET"},
	"trigger":                   {"STOP_LIMIT", "STOP_MARKET"},
	banexg.ParamStopLossPrice:   {"STOP_LOSS_LIMIT", "STOP_LOSS_MARKET"},
	banexg.ParamTakeProfitPrice: {"TAKE_PROFIT_LIMIT", "TAKE_PROFIT_MARKET"},
}

// orderReq is a validated order ready to be signed.
type orderReq struct {
	sign   orderSign
	body   map[string]interface{}
	market *banexg.Market
}

// instruction resolves the time in force of a new order.
func instruction(tif string, postOnly bool) (string, *errs.Error) {
	switch tif {
	case "", banexg.TimeInForceGTC:
	case banexg.TimeInForceIOC:
		return "IOC", nil
	case "POST_ONLY":
		postOnly = true
	case "RPI":
		return "RPI", nil
	default:
		return "", errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce for paradex (GTC/IOC/PO/RPI)")
	}
	if postOnly {
		return "POST_ONLY", nil
	}
	return "GTC", nil
}

// buildOrder validates the arguments of CreateOrder and builds the request body (without signature).
func (e *Paradex) buildOrder(m *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (*orderReq, *errs.Error) {
	side = strings.ToUpper(side)
	if side != "BUY" && side != "SELL" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	isMarket := odType == banexg.OdTypeMarket
	if !isMarket && odType != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeNotSupport, "paradex supports market/limit orders, got: %s", odType)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdSTP)
	if err != nil {
		return nil, err
	}
	trigger, isTP, err := opts.OneTrigger(odType)
	if err != nil {
		return nil, err
	}
	kind := ""
	switch {
	case opts.TriggerPrice > 0:
		kind = "trigger"
	case isTP:
		kind = banexg.ParamTakeProfitPrice
	case trigger > 0:
		kind = banexg.ParamStopLossPrice
	}
	instr, err := instruction(opts.TimeInForce, opts.PostOnly)
	if err != nil {
		return nil, err
	}
	if instr == "POST_ONLY" || instr == "RPI" {
		if isMarket || kind != "" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "market and trigger orders cannot be post only or RPI")
		}
	}
	reduceOnly := opts.ReduceOnly
	closeAll := (kind == banexg.ParamStopLossPrice || kind == banexg.ParamTakeProfitPrice) && amount == 0
	size := "0" // a stop loss / take profit of size 0 closes the whole position
	if !closeAll {
		amt, err := e.PrecAmount(m, amount)
		if err != nil {
			return nil, err
		}
		if amt < m.Precision.Amount || amt <= 0 {
			return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount %v below the min size %v of %s", amount, m.Precision.Amount, m.Symbol)
		}
		size = utils.FmtFloat(amt)
	}
	if kind == banexg.ParamStopLossPrice || kind == banexg.ParamTakeProfitPrice {
		reduceOnly = true
	}
	o := &orderReq{market: m, body: map[string]interface{}{"market": m.ID, "side": side, "size": size, "instruction": instr}}
	o.sign = orderSign{Market: m.ID, Side: side, Size: size, Type: orderTypes[kind][b2i(isMarket)]}
	o.body["type"] = o.sign.Type
	if !isMarket { // the exchange requires the price to be omitted for market orders
		p, err := e.PrecPrice(m, price)
		if err != nil {
			return nil, err
		}
		if p <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "limit order requires a positive price")
		}
		o.sign.Price = utils.FmtFloat(p)
		o.body["price"] = o.sign.Price
	}
	if trigger > 0 {
		tp, err := e.PrecPrice(m, trigger)
		if err != nil {
			return nil, err
		}
		o.body["trigger_price"] = utils.FmtFloat(tp)
	}
	if reduceOnly {
		o.body["flags"] = []string{"REDUCE_ONLY"}
	}
	if cid := opts.ClientOrderID; cid != "" {
		o.body["client_id"] = cid
	}
	if rw := utils.PopMapVal(args, ParamRecvWindow, 0.0); rw > 0 {
		o.body["recv_window"] = int64(rw)
	}
	if stp := opts.SelfTradePrevention; stp != "" {
		o.body["stp"] = stp
	}
	return o, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// signOrder adds the signature and its timestamp to the body.
func (e *Paradex) signOrder(accName string, o *orderReq) *errs.Error {
	a, err := e.account(accName)
	if err != nil {
		return err
	}
	chain, err := e.chainID()
	if err != nil {
		return err
	}
	o.sign.Timestamp = e.VenueMilliSeconds()
	td, serr := orderTypedData(chain, &o.sign)
	if serr != nil {
		return errs.New(errs.CodeParamInvalid, serr)
	}
	sig, serr := signTyped(td, a.address, a.priv)
	if serr != nil {
		return errs.New(errs.CodeSignFail, serr)
	}
	o.body["signature"], o.body["signature_timestamp"] = sig, o.sign.Timestamp
	return nil
}

// CreateOrder places a signed order. params: clientOrderId, postOnly, reduceOnly, timeInForce (GTC/IOC/PO/RPI),
// triggerPrice / stopLossPrice / takeProfitPrice (an amount of 0 with the latter two closes the position),
// recvWindow (ms), selfTradePrevention (EXPIRE_MAKER/EXPIRE_TAKER/EXPIRE_BOTH).
func (e *Paradex) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	o, err := e.buildOrder(m, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	accName := e.GetAccName(args)
	if err = e.signOrder(accName, o); err != nil {
		return nil, err
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	text, err := e.callPrivate(MethodCreateOrder, banexg.AccParams(args, mapToKV(o.body)...))
	if err != nil {
		return nil, err
	}
	return e.decodeOrder(text)
}

func mapToKV(m map[string]interface{}) []interface{} {
	kv := make([]interface{}, 0, len(m)*2)
	for k, v := range m {
		kv = append(kv, k, v)
	}
	return kv
}

func (e *Paradex) decodeOrder(text string) (*banexg.Order, *errs.Error) {
	od, info, err := utils.DecodeItem[Order]([]byte(text))
	if err != nil {
		return nil, err
	}
	return e.parseOrder(od, info), nil
}

// orderRef is the path argument of the order endpoints: an order id, or a client order id when clientOrderId
// is given.
func orderRef(args map[string]interface{}, id string, byID, byCid string) (string, map[string]interface{}, *errs.Error) {
	req := banexg.AccParams(args)
	if cid := utils.GetMapVal(args, banexg.ParamClientOrderId, ""); cid != "" && id == "" {
		req["client_id"] = cid
		return byCid, req, nil
	}
	if id == "" {
		return "", nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	req["order_id"] = id
	return byID, req, nil
}

// CancelOrder queues the cancellation of an order (by id, or by params clientOrderId when id is empty). The
// final state arrives on the order stream.
func (e *Paradex) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	method, req, err := orderRef(args, id, MethodCancelOrder, MethodCancelByCid)
	if err != nil {
		return nil, err
	}
	if _, err = e.callPrivate(method, req); err != nil {
		return nil, err
	}
	res := &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling}
	if id == "" {
		res.ClientOrderID = utils.GetMapVal(args, banexg.ParamClientOrderId, "")
	}
	return res, nil
}

// EditOrder modifies the price and size of an open limit order. Missing arguments keep the current value.
func (e *Paradex) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cur, err := e.FetchOrder(symbol, orderId, args)
	if err != nil {
		return nil, err
	}
	raw, _ := cur.Info.Map()["type"].(string)
	if side == "" {
		side = cur.Side
	}
	size, px := cur.Amount, cur.Price
	if amount > 0 {
		size = amount
	}
	if price > 0 {
		px = price
	}
	size, err = e.PrecAmount(m, size)
	if err != nil {
		return nil, err
	}
	o := &orderReq{market: m, body: map[string]interface{}{"id": orderId, "market": m.ID, "type": raw}}
	o.sign = orderSign{Market: m.ID, Side: strings.ToUpper(side), Type: raw, Size: utils.FmtFloat(size), ModifyID: orderId}
	o.body["side"], o.body["size"] = o.sign.Side, o.sign.Size
	if !strings.Contains(raw, "MARKET") {
		if px, err = e.PrecPrice(m, px); err != nil {
			return nil, err
		}
		o.sign.Price = utils.FmtFloat(px)
		o.body["price"] = o.sign.Price
	}
	if cur.TriggerPrice > 0 {
		o.body["trigger_price"] = utils.FmtFloat(cur.TriggerPrice)
	}
	if err = e.signOrder(e.GetAccName(args), o); err != nil {
		return nil, err
	}
	body := banexg.AccParams(args, mapToKV(o.body)...)
	body["order_id"] = orderId
	text, err := e.callPrivate(MethodModifyOrder, body)
	if err != nil {
		return nil, err
	}
	return e.decodeOrder(text)
}

// cancelStatus maps the cancel reason of a closed order that has no fills left to the standard status.
func cancelStatus(reason string) string {
	switch {
	case strings.Contains(reason, "EXPIRED"):
		return banexg.OdStatusExpired
	case strings.Contains(reason, "NOT_ENOUGH_MARGIN"), strings.Contains(reason, "EXCEEDS"), strings.Contains(reason, "INVALID"),
		strings.Contains(reason, "WOULD_CROSS"), strings.Contains(reason, "REJECT"):
		return banexg.OdStatusRejected
	}
	return banexg.OdStatusCanceled
}

func mapStatus(o *Order, filled float64) string {
	switch o.Status {
	case "CLOSED":
		if o.CancelReason != "" {
			return cancelStatus(o.CancelReason)
		}
		if filled == 0 {
			return banexg.OdStatusCanceled
		}
		return banexg.OdStatusFilled
	default: // NEW, UNTRIGGERED, OPEN
		if filled > 0 {
			return banexg.OdStatusPartFilled
		}
		return banexg.OdStatusOpen
	}
}

var typeNames = map[string]string{
	"LIMIT": banexg.OdTypeLimit, "MARKET": banexg.OdTypeMarket, "STOP_LIMIT": banexg.OdTypeStopLimit, "STOP_MARKET": banexg.OdTypeStopMarket,
	"STOP_LOSS_LIMIT": banexg.OdTypeStopLimit, "STOP_LOSS_MARKET": banexg.OdTypeStopMarket,
	"TAKE_PROFIT_LIMIT": banexg.OdTypeTakeProfitLimit, "TAKE_PROFIT_MARKET": banexg.OdTypeTakeProfitMarket,
}

func (e *Paradex) parseOrder(o *Order, info *banexg.Info) *banexg.Order {
	size, remaining, avg := float64(o.Size), float64(o.RemainingSize), float64(o.AvgFillPrice)
	filled := 0.0
	if avg > 0 { // unfilled orders carry no average price; remaining_size is not reliable for cancelled ones
		filled = math.Max(size-remaining, 0)
	}
	res := &banexg.Order{
		Info: info, ID: o.ID, ClientOrderID: o.ClientID, Symbol: e.SymbolByID(o.Market, ""), Side: sideOf(o.Side),
		Type: typeNames[o.Type], Status: mapStatus(o, filled), PositionSide: banexg.PosSideBoth,
		Price: float64(o.Price), Amount: size, Filled: filled, Remaining: size - filled, Average: avg, Cost: filled * avg,
		Timestamp: o.CreatedAt, LastUpdateTimestamp: o.LastUpdatedAt, ReduceOnly: slices.Contains(o.Flags, "REDUCE_ONLY"),
	}
	if res.Type == "" {
		res.Type = strings.ToLower(o.Type)
	}
	switch o.Instruction {
	case "IOC":
		res.TimeInForce = banexg.TimeInForceIOC
	case "POST_ONLY", "RPI":
		res.TimeInForce, res.PostOnly = banexg.TimeInForcePO, true
	default:
		res.TimeInForce = banexg.TimeInForceGTC
	}
	if t := float64(o.TriggerPrice); t > 0 {
		res.TriggerPrice = t
		switch {
		case strings.HasPrefix(o.Type, "STOP_LOSS"):
			res.StopLossPrice = t
		case strings.HasPrefix(o.Type, "TAKE_PROFIT"):
			res.TakeProfitPrice = t
		default:
			res.StopPrice = t
		}
	}
	if res.LastUpdateTimestamp == 0 {
		res.LastUpdateTimestamp = res.Timestamp
	}
	res.Datetime = utils.ISO8601(res.Timestamp)
	return res
}

// FetchOrder reads an open order; an order that is already closed is looked up in the history (latest 1000).
func (e *Paradex) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	method, req, err := orderRef(args, id, MethodGetOrder, MethodGetByCid)
	if err != nil {
		return nil, err
	}
	text, err := e.callPrivate(method, req)
	if err == nil {
		return e.decodeOrder(text)
	}
	if err.Code != errs.CodeOrderNotFound {
		return nil, err
	}
	cid := utils.GetMapVal(args, banexg.ParamClientOrderId, "")
	orders, herr := e.FetchOrders(symbol, 0, historyScan, args)
	if herr != nil {
		return nil, herr
	}
	for _, od := range orders {
		if id != "" && od.ID == id || id == "" && od.ClientOrderID == cid {
			return od, nil
		}
	}
	return nil, err
}

func (e *Paradex) marketFilter(req map[string]interface{}, symbol string) *errs.Error {
	if symbol == "" {
		return nil
	}
	m, err := e.GetMarket(symbol)
	if err != nil {
		return err
	}
	req["market"] = m.ID
	return nil
}

func (e *Paradex) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	req := banexg.AccParams(args)
	if err := e.marketFilter(req, symbol); err != nil {
		return nil, err
	}
	rows, infos, err := listOf[Order](e, true, MethodOpenOrders, req)
	if err != nil {
		return nil, err
	}
	orders := make([]*banexg.Order, 0, len(rows))
	for i, r := range rows {
		if od := e.parseOrder(r, infos[i]); od.Timestamp >= since {
			orders = append(orders, od)
		}
	}
	slices.SortStableFunc(orders, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if limit > 0 && len(orders) > limit {
		if utils.GetMapVal(args, banexg.ParamFullSnapshot, false) {
			return nil, errs.NewMsg(errs.CodeInvalidData, "open orders exceed limit %d", limit)
		}
		orders = orders[:limit]
	}
	return orders, nil
}

// historyBase builds the filters shared by the history endpoints.
func (e *Paradex) historyBase(args map[string]interface{}, symbol string, since int64) (map[string]interface{}, *errs.Error) {
	base := banexg.AccParams(args)
	if err := e.marketFilter(base, symbol); err != nil {
		return nil, err
	}
	if since > 0 {
		base["start_at"] = since
	}
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		base["end_at"] = until
	}
	return base, nil
}

// FetchOrders reads the order history ascending by creation time; without limit the latest 100 are returned.
func (e *Paradex) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defPageSize
	}
	base, err := e.historyBase(args, symbol, since)
	if err != nil {
		return nil, err
	}
	var orders []*banexg.Order
	err = e.pagedRows(true, MethodOrderHistory, base, limit, func(raw json.RawMessage) (int, *errs.Error) {
		rows, infos, err := utils.DecodeList[Order](raw)
		if err != nil {
			return 0, err
		}
		for i, r := range rows {
			orders = append(orders, e.parseOrder(r, infos[i]))
		}
		return len(rows), nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(orders, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if len(orders) > limit {
		orders = orders[len(orders)-limit:]
	}
	return orders, nil
}

func (e *Paradex) parseFill(f *Fill, info *banexg.Info) *banexg.MyTrade {
	price, size := float64(f.Price), float64(f.Size)
	cur := f.FeeCurrency
	if cur == "" {
		cur = "USDC"
	}
	maker := f.Liquidity == "MAKER"
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: f.ID, Symbol: e.SymbolByID(f.Market, ""), Side: sideOf(f.Side), Type: banexg.OdTypeLimit,
			Amount: size, Price: price, Cost: size * price, Order: f.OrderID, Timestamp: f.CreatedAt, Maker: maker,
			Fee: &banexg.Fee{IsMaker: maker, Currency: cur, Cost: float64(f.Fee)}, Info: info,
		},
		ClientID: f.ClientID, PosSide: banexg.PosSideBoth, Info: info,
	}
}

// FetchMyTrades reads fills ascending by time; without limit the latest 100 fills are returned.
func (e *Paradex) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defPageSize
	}
	base, err := e.historyBase(args, symbol, since)
	if err != nil {
		return nil, err
	}
	var res []*banexg.MyTrade
	err = e.pagedRows(true, MethodFills, base, limit, func(raw json.RawMessage) (int, *errs.Error) {
		rows, infos, err := utils.DecodeList[Fill](raw)
		if err != nil {
			return 0, err
		}
		for i, r := range rows {
			res = append(res, e.parseFill(r, infos[i]))
		}
		return len(rows), nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
