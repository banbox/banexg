package backpack

import (
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const historyPage = 1000

// orderPassKeys are Backpack order fields accepted as-is in params (decimal values may be given as numbers).
var orderPassKeys = []string{"stopLossTriggerPrice", "stopLossTriggerBy",
	"stopLossLimitPrice", "takeProfitTriggerPrice", "takeProfitTriggerBy", "takeProfitLimitPrice",
	"autoBorrow", "autoBorrowRepay", "autoLend", "autoLendRedeem", "slippageTolerance", "slippageToleranceType"}

// orderTif resolves timeInForce and postOnly of an order. Backpack has no post-only time in force: it is the
// separate postOnly flag.
func orderTif(odType string, opts *banexg.OrderOpts) (tif string, postOnly bool, err *errs.Error) {
	postOnly = opts.PostOnly
	if in := opts.TimeInForce; in != "" {
		var ok bool
		if tif, ok = tifs[in]; !ok {
			return "", false, errs.NewMsg(banexg.TifCode(in), "backpack does not support timeInForce %s", in)
		}
	}
	if postOnly && odType == banexg.OdTypeMarket {
		return "", false, errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
	}
	return tif, postOnly, nil
}

// CreateOrder places a market or limit order. Params: postOnly, reduceOnly (perpetuals), timeInForce, clientOrderId
// (decimal uint32), cost (market order quote quantity, spend for buys and proceeds for sells), triggerPrice
// (also stopLossPrice/takeProfitPrice: a conditional order, quantity is sent as triggerQuantity), and the
// Backpack fields in orderPassKeys.
func (e *Backpack) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	body := banexg.AccParams(args, "symbol", market.ID)
	if body["side"], err = sideOf(side); err != nil {
		return nil, err
	}
	odType = strings.ToLower(odType)
	switch odType {
	case banexg.OdTypeMarket:
		body["orderType"] = TypeMarket
	case banexg.OdTypeLimit:
		body["orderType"] = TypeLimit
	default:
		return nil, errs.NewMsg(errs.CodeNotSupport, "backpack supports market and limit orders (use triggerPrice for conditional orders), got: %s", odType)
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdCost|banexg.OrdTriggerBy|banexg.OrdSTP)
	if err != nil {
		return nil, err
	}
	tif, postOnly, err := orderTif(odType, opts)
	if err != nil {
		return nil, err
	}
	if tif != "" {
		body["timeInForce"] = tif
	}
	if postOnly {
		body["postOnly"] = true
	}
	if opts.ReduceOnly {
		if market.Spot {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "reduceOnly applies to perpetual markets only")
		}
		body["reduceOnly"] = true
	}
	if opts.TriggerBy != "" {
		native, ok := map[string]string{banexg.TriggerByLast: "LastPrice", banexg.TriggerByMark: "MarkPrice", banexg.TriggerByIndex: "IndexPrice"}[opts.TriggerBy]
		if !ok {
			return nil, errs.NewMsg(errs.CodeNotSupport, "backpack triggers on last, mark or index, not %q", opts.TriggerBy)
		}
		body["triggerBy"] = native
	}
	if opts.SelfTradePrevention != "" {
		body["selfTradePrevention"] = opts.SelfTradePrevention
	}
	qtyKey := "quantity"
	trigger, _, err := opts.OneTrigger(odType)
	if err != nil {
		return nil, err
	}
	if trigger > 0 {
		if body["triggerPrice"], err = e.priceStr(market, trigger); err != nil {
			return nil, err
		}
		qtyKey = "triggerQuantity"
	}
	switch {
	case odType == banexg.OdTypeMarket && opts.Cost > 0:
		body["quoteQuantity"] = utils.FmtFloat(opts.Cost)
	case amount > 0:
		amt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		body[qtyKey] = utils.FmtFloat(amt)
	default:
		return nil, errs.NewMsg(errs.CodeParamRequired, "order amount (or cost for market orders) required")
	}
	if odType != banexg.OdTypeMarket {
		if price <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "limit order price required")
		}
		if body["price"], err = e.priceStr(market, price); err != nil {
			return nil, err
		}
	}
	if opts.ClientOrderID != "" {
		if body["clientId"], err = clientIdOf(opts.ClientOrderID); err != nil {
			return nil, err
		}
	}
	for _, k := range orderPassKeys {
		if v, ok := args[k]; ok {
			if f, isNum := v.(float64); isNum {
				v = utils.FmtFloat(f)
			}
			body[k] = v
		}
	}
	send.Mark(opts.ClientOrderID)
	o, info, err := banexg.RequestItem[Order](e.Exchange, "CreateOrder", MethodPostOrder, body)
	if err != nil {
		return nil, err
	}
	return parseOrder(e, o, info), nil
}

func (e *Backpack) priceStr(market *banexg.Market, price float64) (string, *errs.Error) {
	p, err := e.PrecPrice(market, price)
	return utils.FmtFloat(p), err
}

// orderRef sets orderId or clientId (never both: a signed request with both fails verification).
func orderRef(req map[string]interface{}, id string, args map[string]interface{}) *errs.Error {
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	switch {
	case id != "":
		req["orderId"] = id
	case cid != "":
		n, err := clientIdOf(cid)
		if err != nil {
			return err
		}
		req["clientId"] = n
	default:
		return errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	return nil
}

func (e *Backpack) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	req := banexg.AccParams(args, "symbol", market.ID)
	if err = orderRef(req, id, args); err != nil {
		return nil, err
	}
	o, info, err := banexg.RequestItem[Order](e.Exchange, "CancelOrder", MethodDelOrder, req)
	if err != nil {
		return nil, err
	}
	return parseOrder(e, o, info), nil
}

// FetchOrder reads an open order; once it has left the book it is looked up in the order history by order id.
func (e *Backpack) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	req := banexg.AccParams(args, "symbol", market.ID)
	if err = orderRef(req, id, args); err != nil {
		return nil, err
	}
	o, info, err := banexg.RequestItem[Order](e.Exchange, "FetchOrder", MethodGetOrder, req)
	if err == nil {
		return parseOrder(e, o, info), nil
	}
	if err.Code != errs.CodeOrderNotFound || id == "" {
		return nil, err
	}
	items, infos, err := banexg.RequestList[Order](e.Exchange, "FetchOrder", MethodGetOrderHistory,
		banexg.AccParams(args, "symbol", market.ID, "orderId", id, "limit", 1))
	if err != nil {
		return nil, err
	}
	for i, it := range items {
		if string(it.Id) == id {
			return parseOrder(e, it, infos[i]), nil
		}
	}
	return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", id)
}

// FetchOpenOrders lists the open orders (conditional orders included) of a symbol; without a symbol, of the market
// given in params[market] or of every market. The endpoint is not paged, so the result is always complete
// (params[fullSnapshot] is accepted).
func (e *Backpack) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarketOpt(symbol, params)
	if err != nil {
		return nil, err
	}
	delete(args, banexg.ParamFullSnapshot)
	req, err := e.orderQuery(args, market)
	if err != nil {
		return nil, err
	}
	items, infos, err := banexg.RequestList[Order](e.Exchange, "FetchOpenOrders", MethodGetOpenOrders, req)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(items))
	for i, it := range items {
		if o := parseOrder(e, it, infos[i]); o.Timestamp >= since {
			res = append(res, o)
		}
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// orderQuery builds the symbol / marketType filters shared by order and fill listings.
func (e *Backpack) orderQuery(args map[string]interface{}, market *banexg.Market) (map[string]interface{}, *errs.Error) {
	req := banexg.AccParams(args)
	if market != nil {
		req["symbol"] = market.ID
		return req, nil
	}
	if mt := utils.PopMapVal(args, banexg.ParamMarket, ""); mt != "" {
		var err *errs.Error
		if req["marketType"], err = apiMarketType(mt); err != nil {
			return nil, err
		}
	}
	return req, nil
}

// FetchOrders lists finished and open orders from the order history, ascending by time (see pageHistory for
// since/limit). The history endpoint has no time filter, so since and params[until] apply to the pages read.
func (e *Backpack) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarketOpt(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	req, err := e.orderQuery(args, market)
	if err != nil {
		return nil, err
	}
	req["sortDirection"] = "Desc"
	rows, err := pageHistory[Order](e, "FetchOrders", MethodGetOrderHistory, req, historyPage, since, limit,
		func(o *Order) int64 { return int64(o.CreatedAt) })
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(rows))
	for _, r := range rows {
		if until <= 0 || int64(r.CreatedAt) < until {
			res = append(res, parseOrder(e, r, nil))
		}
	}
	return res, nil
}

// FetchMyTrades lists account fills ascending by time. Filled is the cumulative size of the order among the returned fills.
func (e *Backpack) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, market, err := e.LoadArgsMarketOpt(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	req, err := e.orderQuery(args, market)
	if err != nil {
		return nil, err
	}
	req["sortDirection"] = "Desc"
	if since > 0 {
		req["from"] = since
	}
	if until > 0 {
		req["to"] = until
	}
	rows, err := pageHistory[Fill](e, banexg.ApiFetchMyTrades, MethodGetFills, req, historyPage, since, limit,
		func(f *Fill) int64 { return int64(f.Timestamp) })
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.MyTrade, 0, len(rows))
	cums := map[string]float64{}
	for _, f := range rows {
		t := parseFill(e, f)
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
		res = append(res, t)
	}
	return res, nil
}

func parseFill(e *Backpack, f *Fill) *banexg.MyTrade {
	price, amount := float64(f.Price), float64(f.Quantity)
	var fee *banexg.Fee
	if f.Fee != 0 {
		fee = &banexg.Fee{IsMaker: f.IsMaker, Currency: e.SafeCurrencyCode(f.FeeSymbol), Cost: float64(f.Fee)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(f.TradeId), Symbol: e.symbolOf(f.Symbol), Side: fromSide(f.Side), Amount: amount, Price: price,
			Cost: amount * price, Order: string(f.OrderId), Timestamp: int64(f.Timestamp), Maker: f.IsMaker, Fee: fee},
		ClientID: string(f.ClientId), Average: price, PosSide: posSideOf(f.Symbol),
	}
}

var orderStatus = map[string]string{
	"New": banexg.OdStatusOpen, "TriggerPending": banexg.OdStatusOpen, "PartiallyFilled": banexg.OdStatusPartFilled,
	"Filled": banexg.OdStatusFilled, "Cancelled": banexg.OdStatusCanceled, "Expired": banexg.OdStatusExpired,
	"TriggerFailed": banexg.OdStatusRejected,
}

func parseOrder(e *Backpack, o *Order, info *banexg.Info) *banexg.Order {
	amount, filled, cost := float64(o.Quantity), float64(o.ExecutedQuantity), float64(o.ExecutedQuoteQuantity)
	if amount == 0 {
		amount = float64(o.TriggerQuantity)
	}
	if amount == 0 { // market order sized in quote currency
		amount = filled
	}
	status, ok := orderStatus[o.Status]
	if !ok {
		status = banexg.OdStatusOpen
	}
	typ := banexg.OdTypeLimit
	if o.OrderType == TypeMarket {
		typ = banexg.OdTypeMarket
	}
	avg := 0.0
	if filled > 0 {
		avg = cost / filled
	}
	remaining := math.Max(amount-filled, 0)
	if o.Status == "Filled" {
		remaining = 0
	}
	return &banexg.Order{
		Info:                info,
		ID:                  string(o.Id),
		ClientOrderID:       string(o.ClientId),
		Timestamp:           int64(o.CreatedAt),
		LastUpdateTimestamp: int64(o.CreatedAt),
		Status:              status,
		Symbol:              e.symbolOf(o.Symbol),
		Type:                typ,
		TimeInForce:         o.TimeInForce,
		Side:                fromSide(o.Side),
		PositionSide:        posSideOf(o.Symbol),
		Price:               float64(o.Price),
		Average:             avg,
		Amount:              amount,
		Filled:              filled,
		Remaining:           remaining,
		TriggerPrice:        float64(o.TriggerPrice),
		StopLossPrice:       float64(o.StopLossTriggerPrice),
		TakeProfitPrice:     float64(o.TakeProfitTriggerPrice),
		Cost:                cost,
		PostOnly:            o.PostOnly,
		ReduceOnly:          o.ReduceOnly,
	}
}

var _ banexg.OrderEventCapability = (*Backpack)(nil)
var _ banexg.ClientOrderCapability = (*Backpack)(nil)

// Backpack's clientId is a uint32: the top 8 bits hold a hash of the namespace, the low 24 bits the order id
// (so order ids wrap after 16777215). The random suffix of other adapters does not fit and is ignored.
func clientNsByte(namespace string) uint64 {
	h := uint32(2166136261)
	for _, c := range []byte(namespace) {
		h = (h ^ uint32(c)) * 16777619
	}
	return uint64(h & 0xFF)
}

func (*Backpack) BuildClientOrderID(namespace string, orderID int64, _ string, _ bool) string {
	return strconv.FormatUint(clientNsByte(namespace)<<24|uint64(orderID)&0xFFFFFF, 10)
}

// ParseClientOrderID returns the order id of a clientId built by BuildClientOrderID (0 when the namespace differs).
func (*Backpack) ParseClientOrderID(botName, clientID string) int64 {
	n, err := clientIdOf(clientID)
	if err != nil || uint64(n)>>24 != clientNsByte(botName) {
		return 0
	}
	return int64(n & 0xFFFFFF)
}
