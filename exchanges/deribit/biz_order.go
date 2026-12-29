package deribit

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

const (
	histPage = 1000 // max rows per history page
	// the history endpoints serve only recent rows (orders 30 min, trades 24 h) unless historical=true
	orderRecentMs = int64(30 * 60 * 1000)
	tradeRecentMs = int64(24 * 3600 * 1000)
	maxLabelLen   = 64
)

// orderTypeBack maps Deribit order types to banexg order types.
var orderTypeBack = map[string]string{
	"limit": banexg.OdTypeLimit, "market": banexg.OdTypeMarket, "market_limit": banexg.OdTypeMarket,
	"stop_limit": banexg.OdTypeStopLimit, "stop_market": banexg.OdTypeStopMarket,
	"take_limit": banexg.OdTypeTakeProfitLimit, "take_market": banexg.OdTypeTakeProfitMarket,
	"trailing_stop": banexg.OdTypeTrailingStopMarket,
}

func orderStatus(state string, filled, amount float64) string {
	switch state {
	case "open", "untriggered":
		if filled > 0 {
			return banexg.OdStatusPartFilled
		}
		return banexg.OdStatusOpen
	case "filled":
		return banexg.OdStatusFilled
	case "rejected":
		return banexg.OdStatusRejected
	case "cancelled":
		return banexg.OdStatusCanceled
	}
	if filled > 0 && filled >= amount { // archive
		return banexg.OdStatusFilled
	}
	return banexg.OdStatusCanceled
}

// posSideOf is the position side of orders and fills: derivatives are one-way (net) positions, spot has none.
func posSideOf(m *banexg.Market) string {
	if m != nil && m.Contract {
		return banexg.PosSideBoth
	}
	return ""
}

func (e *Deribit) parseOrder(o *OrderRsp, info *banexg.Info) *banexg.Order {
	market := e.MarketByID(o.InstrumentName, "")
	symbol := o.InstrumentName
	var feeCur string
	if market != nil {
		symbol, feeCur = market.Symbol, market.Settle
	}
	filled, amount, avg := float64(o.FilledAmount), float64(o.Amount), float64(o.AveragePrice)
	upd := int64(o.LastUpdateTimestamp)
	od := &banexg.Order{
		Info:                info,
		ID:                  o.OrderID,
		ClientOrderID:       o.Label,
		Timestamp:           int64(o.CreationTimestamp),
		Datetime:            utils.ISO8601(int64(o.CreationTimestamp)),
		LastUpdateTimestamp: upd,
		Status:              orderStatus(o.OrderState, filled, amount),
		Symbol:              symbol,
		Type:                orderTypeBack[o.OrderType],
		TimeInForce:         tifBack[o.TimeInForce],
		Side:                strings.ToLower(o.Direction),
		Price:               float64(o.Price),
		Average:             avg,
		Amount:              amount,
		Filled:              filled,
		Remaining:           math.Max(amount-filled, 0),
		PositionSide:        posSideOf(market),
		TriggerPrice:        float64(o.TriggerPrice),
		Cost:                banexg.FillCost(market, filled, avg),
		PostOnly:            o.PostOnly,
		ReduceOnly:          o.ReduceOnly,
	}
	if filled > 0 {
		od.LastTradeTimestamp = upd
	}
	if o.Commission != 0 {
		od.Fee = &banexg.Fee{Currency: feeCur, Cost: math.Abs(float64(o.Commission))}
	}
	return od
}

func (e *Deribit) parseTrade(t *TradeRsp, info *banexg.Info) *banexg.Trade {
	market := e.MarketByID(t.InstrumentName, "")
	symbol := t.InstrumentName
	if market != nil {
		symbol = market.Symbol
	}
	amount, price := float64(t.Amount), float64(t.Price)
	tr := &banexg.Trade{
		ID: t.TradeID, Symbol: symbol, Side: strings.ToLower(t.Direction), Type: orderTypeBack[t.OrderType],
		Amount: amount, Price: price, Cost: banexg.FillCost(market, amount, price), Order: t.OrderID,
		Timestamp: int64(t.Timestamp), Maker: t.Liquidity == "M", Info: info,
	}
	if t.Fee != 0 {
		tr.Fee = &banexg.Fee{Currency: t.FeeCurrency, Cost: float64(t.Fee), IsMaker: tr.Maker}
	}
	return tr
}

func (e *Deribit) parseMyTrade(t *TradeRsp, info *banexg.Info) *banexg.MyTrade {
	tr := e.parseTrade(t, info)
	return &banexg.MyTrade{Trade: *tr, Filled: tr.Amount, ClientID: t.Label, Average: tr.Price, State: t.State,
		PosSide: posSideOf(e.MarketByID(t.InstrumentName, "")), ReduceOnly: t.ReduceOnly, Info: info}
}

// parseOrderResult builds the order of a buy/sell/edit result with its immediate fills.
func (e *Deribit) parseOrderResult(res *OrderResult, info *banexg.Info) *banexg.Order {
	m := info.Map()
	orderInfo, _ := m["order"].(map[string]interface{})
	od := e.parseOrder(&res.Order, banexg.InfoOf(orderInfo))
	trades, _ := m["trades"].([]interface{})
	for i := range res.Trades {
		tInfo, _ := trades[i].(map[string]interface{})
		od.Trades = append(od.Trades, e.parseTrade(&res.Trades[i], banexg.InfoOf(tInfo)))
	}
	if od.Fee == nil { // the order row carries no commission (only some states do); the fills do
		for _, tr := range od.Trades {
			if tr.Fee == nil {
				continue
			}
			if od.Fee == nil {
				od.Fee = &banexg.Fee{Currency: tr.Fee.Currency}
			}
			od.Fee.Cost += tr.Fee.Cost
		}
	}
	return od
}

// fmtPrice rounds price to the tick valid at that price level and formats it without float noise.
func fmtPrice(m *banexg.Market, price float64) string {
	tick := tickFor(m, price)
	if tick <= 0 {
		return utils.FmtFloat(price)
	}
	dec := 0
	if _, frac, ok := strings.Cut(utils.FmtFloat(tick), "."); ok {
		dec = len(frac)
	}
	return strconv.FormatFloat(math.Round(price/tick)*tick, 'f', dec, 64)
}

// orderTypeOf resolves the Deribit order type: a trigger price makes stop_* (stop loss) or take_* orders.
func orderTypeOf(odType string, price, stop, take float64) string {
	prefix := ""
	switch {
	case stop > 0:
		prefix = "stop_"
	case take > 0:
		prefix = "take_"
	}
	if odType == banexg.OdTypeMarket || price <= 0 {
		if prefix == "" {
			return "market"
		}
		return prefix + "market"
	}
	if prefix == "" {
		return "limit"
	}
	return prefix + "limit"
}

// triggerPrices checks the order type and returns the stop loss or take profit trigger: triggerPrice follows the
// order type (stop loss unless take_profit_*). A trigger type needs a trigger, a limit type a price.
func triggerPrices(odType string, price float64, o *banexg.OrderOpts) (stop, take float64, err *errs.Error) {
	switch odType {
	case banexg.OdTypeMarket, banexg.OdTypeLimit, banexg.OdTypeStopMarket, banexg.OdTypeStopLimit,
		banexg.OdTypeTakeProfitMarket, banexg.OdTypeTakeProfitLimit:
	default:
		return 0, 0, errs.NewMsg(errs.CodeNotSupport, "deribit does not support order type %s", odType)
	}
	trig, isTP, err := o.OneTrigger(odType)
	if err != nil {
		return 0, 0, err
	}
	if isTP {
		take = trig
	} else {
		stop = trig
	}
	return stop, take, banexg.CheckLimitPrice(odType, price)
}

// applyTif sets time_in_force/post_only from the options and the order type.
func applyTif(req map[string]interface{}, o *banexg.OrderOpts, odType string) *errs.Error {
	tif := o.TimeInForce
	if v, ok := tifMap[tif]; ok {
		req["time_in_force"] = v
	} else if tif != "" {
		return errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce: %s", tif)
	}
	if o.PostOnly {
		if strings.HasSuffix(odType, "market") {
			return errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		req["post_only"] = true
	}
	return nil
}

func (e *Deribit) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	method := MethodBuy
	switch strings.ToLower(side) {
	case banexg.OdSideBuy:
	case banexg.OdSideSell:
		method = MethodSell
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdTriggerBy)
	if err != nil {
		return nil, err
	}
	stop, take, err := triggerPrices(odType, price, opts)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(odType, "market") {
		price = 0
	}
	typ, trigger := orderTypeOf(odType, price, stop, take), max(stop, take)
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	if amt <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum order size (%v)", amount, market.Precision.Amount)
	}
	req := args
	req["instrument_name"], req["amount"] = market.ID, utils.FmtFloat(amt)
	req["type"] = typ
	if strings.HasSuffix(typ, "limit") {
		req["price"] = fmtPrice(market, price)
	}
	if trigger > 0 {
		req["trigger_price"] = fmtPrice(market, trigger)
		trigBy, err := banexg.PopTriggerBy(map[string]interface{}{banexg.ParamTriggerBy: opts.TriggerBy}, triggerSources)
		if err != nil {
			return nil, err
		}
		req["trigger"] = cmp.Or(trigBy, triggerLast) // required by Deribit for stop/take orders
	}
	if err = applyTif(req, opts, odType); err != nil {
		return nil, err
	}
	if cid := opts.ClientOrderID; cid != "" {
		if len(cid) > maxLabelLen {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "deribit client order id (label) allows at most %d characters", maxLabelLen)
		}
		req["label"] = cid
	}
	if opts.ReduceOnly {
		req["reduce_only"] = true
	}
	send.Mark(opts.ClientOrderID)
	return e.orderCall("CreateOrder", method, req)
}

func (e *Deribit) orderCall(caller, method string, req map[string]interface{}) (*banexg.Order, *errs.Error) {
	res, info, err := utils.ItemOf[OrderResult](e.RequestData(caller, method, req))
	if err != nil {
		return nil, err
	}
	return e.parseOrderResult(res, info), nil
}

// EditOrder changes amount and price of an open order (side is fixed by the order); amount is required.
func (e *Deribit) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if orderId == "" || amount <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "deribit EditOrder needs the order id and a positive amount")
	}
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	if _, err = e.ParseOrderOpts(args, market, 0); err != nil {
		return nil, err
	}
	args["order_id"], args["amount"] = orderId, utils.FmtFloat(amt)
	if price > 0 {
		args["price"] = fmtPrice(market, price)
	}
	return e.orderCall("EditOrder", MethodEdit, args)
}

func (e *Deribit) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	args := utils.SafeParams(params)
	args["order_id"] = id
	delete(args, banexg.ParamSymbol)
	o, info, err := utils.ItemOf[OrderRsp](e.RequestData("CancelOrder", MethodCancel, args))
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

// FetchOrder returns one order. The documented order object has no fee: ParamCompleteOrder reads the order's fills
// (one more private request) and fills Fee and Trades from them.
func (e *Deribit) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	args := utils.SafeParams(params)
	args["order_id"] = id
	delete(args, banexg.ParamSymbol)
	complete := utils.PopMapVal(args, banexg.ParamCompleteOrder, false)
	o, info, err := utils.ItemOf[OrderRsp](e.RequestData("FetchOrder", MethodGetOrderState, args))
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(o, info)
	if complete && od.Filled > 0 {
		return e.completeOrder(od, args)
	}
	return od, nil
}

// completeOrder sets the Trades, Fee and LastTradeTimestamp of an order from its fills. Deribit serves fills of the
// last 24h there and older ones as historical records; it fails when they do not add up to the filled amount.
func (e *Deribit) completeOrder(od *banexg.Order, orderArgs map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(orderArgs)
	var rows []*TradeRsp
	var infos []*banexg.Info
	var err *errs.Error
	var filled, fee decimal.Decimal
	want := decimal.NewFromFloat(od.Filled).Round(8)
	for _, historical := range []bool{false, true} {
		if historical {
			args["historical"] = true
		}
		rows, infos, err = utils.ListOf[TradeRsp](e.RequestData("FetchOrder", MethodGetOrderTrades, args))
		if err != nil {
			return nil, err
		}
		filled = decimal.Zero
		for _, t := range rows {
			filled = filled.Add(decimal.NewFromFloat(float64(t.Amount)))
		}
		if filled.Round(8).Equal(want) {
			break
		}
	}
	if !filled.Round(8).Equal(want) {
		return nil, errs.NewMsg(errs.CodeInvalidData, "incomplete execution history for order %s: %s of %s", od.ID, filled, want)
	}
	od.Trades, od.Fee = nil, &banexg.Fee{}
	for i, t := range rows {
		if t.OrderID != od.ID || od.Fee.Currency != "" && t.FeeCurrency != od.Fee.Currency {
			return nil, errs.NewMsg(errs.CodeInvalidData, "invalid execution history for order %s", od.ID)
		}
		od.Fee.Currency = t.FeeCurrency
		fee = fee.Add(decimal.NewFromFloat(float64(t.Fee)))
		tr := e.parseTrade(t, infos[i])
		od.Trades = append(od.Trades, tr)
		od.LastTradeTimestamp = max(od.LastTradeTimestamp, tr.Timestamp)
	}
	od.Fee.Cost = fee.InexactFloat64()
	return od, nil
}

// FetchOpenOrders lists open orders of a symbol, or of all instruments (params market narrows the kind).
func (e *Deribit) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	method := MethodGetOpenOrders
	marketType := ""
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		method, args["instrument_name"] = MethodGetOpenOrdersBy, m.ID
		delete(args, banexg.ParamMarket)
	} else if mt, ok := args[banexg.ParamMarket].(string); ok {
		delete(args, banexg.ParamMarket)
		marketType = mt
		switch mt {
		case banexg.MarketSpot, banexg.MarketOption:
			args["kind"] = mt
		default:
			args["kind"] = KindFuture
		}
	}
	items, infos, err := utils.ListOf[OrderRsp](e.RequestData("FetchOpenOrders", method, args))
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for i, it := range items {
		if m := e.MarketByID(it.InstrumentName, ""); marketType != "" && m != nil && m.Type != marketType {
			continue
		}
		if od := e.parseOrder(it, infos[i]); od.Timestamp >= since {
			res = append(res, od)
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, true, limit), nil
}

// pageOrders reads order history newest first, one pass per data window: the recent window and, when since
// reaches back beyond it, the historical=true window. Rows are deduplicated by order id; paging stops once
// rows are older than since or want rows were read.
func (e *Deribit) pageOrders(args map[string]interface{}, since int64, want int) ([]*OrderRsp, []*banexg.Info, *errs.Error) {
	var rows []*OrderRsp
	var infos []*banexg.Info
	seen := map[string]bool{}
	windows := []bool{false}
	if since > 0 && e.MilliSeconds()-since > orderRecentMs {
		windows = append(windows, true)
	}
	for _, hist := range windows {
		for offset := 0; len(rows) < want; offset += histPage {
			req := utils.SafeParams(args)
			req["count"], req["offset"] = histPage, offset
			if hist {
				req["historical"] = true
			}
			items, itemInfos, err := utils.ListOf[OrderRsp](e.RequestData("FetchOrders", MethodGetOrderHistory, req))
			if err != nil {
				return nil, nil, err
			}
			stop := len(items) < histPage
			for i, it := range items {
				if since > 0 && int64(it.CreationTimestamp) < since {
					stop = true
				} else if !seen[it.OrderID] {
					seen[it.OrderID] = true
					rows, infos = append(rows, it), append(infos, itemInfos[i])
				}
			}
			if stop {
				break
			}
		}
	}
	return rows, infos, nil
}

// FetchOrders returns the orders of a symbol ascending (symbol required). Deribit keeps recent orders only
// (30 minutes) unless historical data is requested; since older than that also reads the historical window.
func (e *Deribit) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["instrument_name"], args["include_unfilled"], args["include_old"] = market.ID, true, true
	want := limit
	if want <= 0 {
		want = 100
		if since > 0 {
			want = math.MaxInt32
		}
	}
	rows, infos, err := e.pageOrders(args, since, want)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(rows))
	for i, it := range rows {
		res = append(res, e.parseOrder(it, infos[i]))
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return utils.Clip(res, true, limit), nil
}
