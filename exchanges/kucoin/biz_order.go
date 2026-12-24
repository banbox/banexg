package kucoin

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	spotPageLimit = 100
	futPageLimit  = 500
	maxOrderPages = 50
)

// orderTif resolves KuCoin's timeInForce (GTC/IOC/FOK) from the order type and options.
func orderTif(odType, tif string, postOnly bool) (string, *errs.Error) {
	if tif != "" {
		if _, ok := tifMap[tif]; !ok {
			return "", errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce: %s", tif)
		}
	}
	if odType == banexg.OdTypeMarket {
		if postOnly {
			return "", errs.NewMsg(errs.CodeParamInvalid, "market orders cannot be postOnly")
		}
		tif = ""
	}
	return tif, nil
}

func (e *KuCoin) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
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
	isMarket := odType == banexg.OdTypeMarket
	if !isMarket && odType != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeNotSupport, "kucoin supports market/limit orders, got: %s", odType)
	}
	supported := banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdSTP
	if market.Spot {
		supported |= banexg.OrdCost
	} else {
		supported |= banexg.OrdReduceOnly | banexg.OrdPosSide | banexg.OrdTrigger | banexg.OrdSLTP |
			banexg.OrdTriggerBy | banexg.OrdTriggerDir
	}
	if err = banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	opts, err := e.ParseOrderOpts(args, market, supported)
	if err != nil {
		return nil, err
	}
	cid := opts.ClientOrderID
	if cid == "" {
		cid = utils.RandHex(16) // KuCoin requires a clientOid (32 chars) on every order
	} else if cid, err = normClientId(cid); err != nil {
		return nil, err
	}
	body := map[string]interface{}{"symbol": market.ID, "side": side, "clientOid": cid}
	if opts.SelfTradePrevention != "" {
		body["stp"] = opts.SelfTradePrevention
	}
	tif, err := orderTif(odType, opts.TimeInForce, opts.PostOnly)
	if err != nil {
		return nil, err
	}
	if tif != "" {
		body["timeInForce"] = tif
	}
	if opts.PostOnly {
		body["postOnly"] = true
	}
	body["type"] = banexg.OdTypeLimit
	if isMarket {
		body["type"] = banexg.OdTypeMarket
	} else {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		body["price"] = utils.FmtFloat(p)
	}
	method := MethodSpotPostOrder
	if market.Spot {
		err = e.fillSpotOrder(market, body, amount, opts)
	} else {
		method = MethodFutPostOrder
		err = e.fillFutOrder(market, body, side, amount, opts, args)
	}
	if err != nil {
		return nil, err
	}
	for k, v := range args { // remaining native fields (stp, remark, tags, ...) pass through
		body[k] = v
	}
	body[banexg.ParamAccount] = e.GetAccName(params)
	send.Mark(cid)
	raw, err := e.RequestData("CreateOrder", method, body)
	if err != nil {
		return nil, err
	}
	var ack struct {
		OrderId   string `json:"orderId"`
		ClientOid string `json:"clientOid"`
	}
	if err = utils.UnmarshalTo(raw, &ack); err != nil {
		return nil, err
	}
	mul := banexg.SizeMul(market)
	size := amount
	if !market.Spot {
		size = float64(body["size"].(int64)) * mul
	}
	px, _ := body["price"].(string)
	return &banexg.Order{
		ID:            ack.OrderId,
		ClientOrderID: body["clientOid"].(string),
		Timestamp:     e.MilliSeconds(),
		Status:        banexg.OdStatusOpen,
		Symbol:        market.Symbol,
		Type:          odType,
		TimeInForce:   tif,
		Side:          side,
		Price:         utils.StrToFloat(px),
		Amount:        size,
		Remaining:     size,
		PostOnly:      opts.PostOnly,
		ReduceOnly:    body["reduceOnly"] == true,
		Info:          banexg.InfoOf(map[string]interface{}{"orderId": ack.OrderId, "clientOid": ack.ClientOid}),
	}, nil
}

// fillSpotOrder sets the spot size; market buys may be sized by quote funds through params cost.
func (e *KuCoin) fillSpotOrder(market *banexg.Market, body map[string]interface{}, amount float64, opts *banexg.OrderOpts) *errs.Error {
	if opts.Cost > 0 && body["type"] == banexg.OdTypeMarket {
		cost, err := e.PrecCost(market, opts.Cost)
		body["funds"] = utils.FmtFloat(cost)
		return err
	}
	amt, err := e.PrecAmount(market, amount)
	body["size"] = utils.FmtFloat(amt)
	return err
}

// futLots converts a base-unit amount to a lot count.
func (e *KuCoin) futLots(market *banexg.Market, amount float64) (int64, *errs.Error) {
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return 0, err
	}
	n := int64(math.Round(amt / banexg.SizeMul(market)))
	if n < 1 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "amount %v is below the minimum order size (%v)", amount, market.Precision.Amount)
	}
	return n, nil
}

// stopDirection returns KuCoin's stop "up"/"down" for a trigger order: a stop loss (and plain trigger)
// fires against the position (sell below, buy above), a take profit in its favour.
func stopDirection(side string, takeProfit bool) string {
	up := side == banexg.OdSideBuy
	if takeProfit {
		up = !up
	}
	if up {
		return "up"
	}
	return "down"
}

func (e *KuCoin) fillFutOrder(market *banexg.Market, body map[string]interface{}, side string, amount float64, opts *banexg.OrderOpts, args map[string]interface{}) *errs.Error {
	lots, err := e.futLots(market, amount)
	if err != nil {
		return err
	}
	body["size"] = lots
	lev := utils.PopMapVal(args, banexg.ParamLeverage, 0.0)
	if lev <= 0 {
		lev = e.cachedLeverage(e.GetAccName(args), market.Symbol)
	}
	body[banexg.ParamLeverage] = utils.FmtFloat(lev)
	if mode := utils.PopMapVal(args, banexg.ParamMarginMode, ""); mode != "" {
		if mode, err = banexg.NormalizeMarginMode(mode); err != nil {
			return err
		}
		body["marginMode"] = strings.ToUpper(mode)
	}
	if opts.ReduceOnly {
		body["reduceOnly"] = true
	}
	if pos := opts.PositionSide; pos != "" && pos != banexg.PosSideBoth {
		return errs.NewMsg(errs.CodeNotSupport, "kucoin futures only supports one-way positions, got positionSide=%s", pos)
	}
	if body["timeInForce"] == "FOK" {
		return errs.NewMsg(errs.CodeNotSupport, "kucoin futures supports GTC/IOC only")
	}
	trig, isTP, err := opts.OneTrigger(body["type"].(string))
	if err != nil || trig == 0 {
		return err
	}
	p, err := e.PrecPrice(market, trig)
	if err != nil {
		return err
	}
	dir := opts.TriggerDirection
	if dir == "" {
		dir = stopDirection(side, isTP)
	}
	body["stop"], body["stopPrice"] = dir, utils.FmtFloat(p)
	by, err := banexg.PopTriggerBy(map[string]interface{}{banexg.ParamTriggerBy: opts.TriggerBy}, stopPriceTypes)
	if err != nil {
		return err
	}
	if by != "" {
		body[paramStopPriceType] = by
	} else if _, ok := args[paramStopPriceType]; !ok {
		body[paramStopPriceType] = "TP"
	}
	return nil
}

func (e *KuCoin) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Spot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "kucoin futures has no amend order endpoint; cancel and recreate")
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID)
	if err != nil {
		return nil, err
	}
	if orderId != "" {
		args["orderId"] = orderId
	} else if opts.ClientOrderID != "" {
		args["clientOid"] = opts.ClientOrderID
	} else {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	args["symbol"] = market.ID
	if amount > 0 {
		amt, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		args["newSize"] = utils.FmtFloat(amt)
	}
	if price > 0 {
		p, err := e.PrecPrice(market, price)
		if err != nil {
			return nil, err
		}
		args["newPrice"] = utils.FmtFloat(p)
	}
	raw, err := e.RequestData("EditOrder", MethodSpotAlterOrder, args)
	if err != nil {
		return nil, err
	}
	var ack struct {
		NewOrderId string `json:"newOrderId"`
	}
	if err = utils.UnmarshalTo(raw, &ack); err != nil {
		return nil, err
	}
	// the alter call is cancel-and-replace: the order gets a new id
	return e.FetchOrder(symbol, ack.NewOrderId, banexg.AccParams(params))
}

// orderMethods are the single-order endpoints of one operation: by order id and by client id, spot and futures.
type orderMethods struct{ spotId, spotCli, futId, futCli string }

// orderRequest runs a single-order endpoint selected by id or clientOrderId (get/cancel).
func (e *KuCoin) orderRequest(caller string, ms orderMethods, id, symbol string, params map[string]interface{}) (json.RawMessage, *banexg.Market, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, nil, err
	}
	byId, byCli := ms.spotId, ms.spotCli
	if !market.Spot {
		byId, byCli = ms.futId, ms.futCli
	}
	cid := utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	method := byId
	switch {
	case id != "":
		args["orderId"] = id
	case cid != "":
		method, args["clientOid"] = byCli, cid
	default:
		return nil, nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	args["symbol"] = market.ID
	if !market.Spot && method == byId {
		delete(args, "symbol") // futures id endpoints take no symbol
	}
	raw, err := e.RequestData(caller, method, args)
	return raw, market, err
}

func (e *KuCoin) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	_, market, err := e.orderRequest("CancelOrder", orderMethods{MethodSpotDelOrder, MethodSpotDelOrderCli, MethodFutDelOrder, MethodFutDelOrderCli}, id, symbol, params)
	if err != nil {
		return nil, err
	}
	// KuCoin acknowledges the cancel request; the final state arrives through the order query or stream
	return &banexg.Order{ID: id, Symbol: market.Symbol, Status: banexg.OdStatusCanceling,
		ClientOrderID: utils.GetMapVal(params, banexg.ParamClientOrderId, "")}, nil
}

func (e *KuCoin) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	raw, market, err := e.orderRequest("FetchOrder", orderMethods{MethodSpotGetOrder, MethodSpotGetOrderCli, MethodFutGetOrder, MethodFutGetOrderCli}, id, symbol, params)
	if err != nil {
		return nil, err
	}
	o, info, err := utils.DecodeItem[Order](raw)
	if err != nil {
		return nil, err
	}
	return parseOrder(o, info, market), nil
}

// orderQuery resolves market type, optional market and the time range of order listings.
func (e *KuCoin) orderQuery(symbol string, since int64, params map[string]interface{}) (map[string]interface{}, *banexg.Market, string, *errs.Error) {
	args := utils.SafeParams(params)
	var market *banexg.Market
	var err *errs.Error
	marketType := ""
	if symbol != "" {
		if args, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, nil, "", err
		}
		marketType = market.Type
		args["symbol"] = market.ID
	} else if marketType, _, err = e.LoadArgsMarketType(args); err != nil {
		return nil, nil, "", err
	}
	if since > 0 {
		args["startAt"] = since
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["endAt"] = until
	}
	return args, market, marketType, nil
}

// FetchOpenOrders lists open orders. Spot lists every symbol with open orders when symbol is empty;
// futures include untriggered stop orders when ParamAlgoOrder or ParamFullSnapshot is set.
func (e *KuCoin) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, 0, params)
	if err != nil {
		return nil, err
	}
	snapshot := utils.PopMapVal(args, banexg.ParamFullSnapshot, false)
	algoOnly := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	var res []*banexg.Order
	if marketType == banexg.MarketSpot {
		if algoOnly {
			return nil, errs.NewMsg(errs.CodeNotSupport, "kucoin spot trigger orders are not supported by this adapter")
		}
		res, err = e.spotOpenOrders(market, args)
	} else {
		if !algoOnly {
			args["status"] = "active"
			res, err = e.pageFutOrders(MethodFutGetOrders, "FetchOpenOrders", market, utils.SafeParams(args), limit)
		}
		if err == nil && (algoOnly || snapshot) {
			var stops []*banexg.Order
			stops, err = e.pageFutOrders(MethodFutGetStops, "FetchOpenOrders", market, utils.SafeParams(args), limit)
			res = append(res, stops...)
		}
	}
	if err != nil {
		return nil, err
	}
	return banexg.ClipOrdersSince(res, since, limit), nil
}

func (e *KuCoin) spotOpenOrders(market *banexg.Market, args map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	symbols := []string{}
	if market != nil {
		symbols = append(symbols, market.ID)
	} else {
		data, _, err := banexg.RequestItem[struct {
			Symbols []string `json:"symbols"`
		}](e.Exchange, "FetchOpenOrders", MethodSpotGetOpenSyms, banexg.AccParams(args))
		if err != nil {
			return nil, err
		}
		symbols = data.Symbols
	}
	var res []*banexg.Order
	for _, sym := range symbols {
		items, infos, err := banexg.RequestList[Order](e.Exchange, "FetchOpenOrders", MethodSpotGetOpen, banexg.AccParams(args, "symbol", sym))
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseOrder(it, infos[i], e.MarketByID(it.Symbol, banexg.MarketSpot)))
		}
	}
	return res, nil
}

// pageItems reads a paged listing ({items, lastId, totalPage}) until the last page or `want` rows (all pages when
// want <= 0): HF spot listings (max 100 rows) page with lastId, futures listings (max 1000) with currentPage.
func pageItems[T any](e *KuCoin, caller, method string, args map[string]interface{}, want int, byLastId bool) ([]*T, []*banexg.Info, *errs.Error) {
	size := futPageLimit
	sizeKey := "pageSize"
	if byLastId {
		size, sizeKey = spotPageLimit, "limit"
	}
	if want > 0 {
		size = min(want, size)
	}
	args[sizeKey] = size
	var items []*T
	var infos []*banexg.Info
	for page := 1; page <= maxOrderPages; page++ {
		if !byLastId {
			args["currentPage"] = page
		}
		raw, err := e.RequestData(caller, method, args)
		if err != nil {
			return nil, nil, err
		}
		var data struct {
			Items     json.RawMessage `json:"items"`
			LastId    utils.Num       `json:"lastId"`
			TotalPage utils.Num       `json:"totalPage"`
		}
		if err = utils.UnmarshalTo(raw, &data); err != nil {
			return nil, nil, err
		}
		part, pinfos, err := utils.DecodeList[T](data.Items)
		if err != nil {
			return nil, nil, err
		}
		items, infos = append(items, part...), append(infos, pinfos...)
		if len(part) < size || want > 0 && len(items) >= want || !byLastId && page >= int(data.TotalPage) || byLastId && data.LastId == 0 {
			break
		}
		if byLastId {
			args["lastId"] = int64(data.LastId)
		}
	}
	return items, infos, nil
}

// pageFutOrders reads futures order pages up to want orders.
func (e *KuCoin) pageFutOrders(method, caller string, market *banexg.Market, args map[string]interface{}, want int) ([]*banexg.Order, *errs.Error) {
	delete(args, "symbol")
	if market != nil {
		args["symbol"] = market.ID
	}
	items, infos, err := pageItems[Order](e, caller, method, args, want, false)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(items))
	for i, it := range items {
		m := market
		if m == nil {
			m = e.futMarket(it.Symbol)
		}
		res = append(res, parseOrder(it, infos[i], m))
	}
	return res, nil
}

// FetchOrders lists finished orders. Spot requires a symbol (and covers the HF done list, newest first
// paged with lastId); futures list all symbols when none is given.
func (e *KuCoin) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, market, marketType, err := e.orderQuery(symbol, since, params)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	if marketType == banexg.MarketSpot {
		if market == nil {
			return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for kucoin spot FetchOrders")
		}
		var items []*Order
		var infos []*banexg.Info
		if items, infos, err = pageItems[Order](e, "FetchOrders", MethodSpotGetDone, args, limit, true); err == nil {
			for i, it := range items {
				res = append(res, parseOrder(it, infos[i], market))
			}
		}
	} else {
		args["status"] = "done"
		res, err = e.pageFutOrders(MethodFutGetOrders, "FetchOrders", market, args, limit)
	}
	if err != nil {
		return nil, err
	}
	return banexg.ClipOrdersSince(res, since, limit), nil
}

// parseOrder converts a spot HF order or a futures order. Futures sizes are lots (converted with the
// contract multiplier); spot market buys sized by funds report the filled quantity as amount.
func parseOrder(o *Order, info *banexg.Info, market *banexg.Market) *banexg.Order {
	spot := market == nil || market.Spot
	mul := banexg.SizeMul(market)
	symbol := o.Symbol
	if market != nil {
		symbol = market.Symbol
	}
	size, filled, avg, cost := float64(o.Size), float64(o.DealSize), 0.0, 0.0
	active, updated := o.Active, int64(o.LastUpdatedAt)
	if spot {
		cost = float64(o.DealFunds)
		if filled > 0 {
			avg = cost / filled
		}
		if size == 0 {
			size = filled // market order sized by funds
		}
	} else {
		active, updated = o.IsActive || o.Status == "open", int64(o.UpdatedAt)
		size, filled = size*mul, math.Max(filled, float64(o.FilledSize))*mul
		avg = float64(o.AvgDealPrice)
		if market != nil {
			cost = banexg.FillCost(market, filled, avg)
		}
	}
	posSide := ""
	if !spot {
		posSide = banexg.PosSideBoth // kucoin futures are one-way only
	}
	status := banexg.OdStatusOpen
	switch {
	case active && filled > 0:
		status = banexg.OdStatusPartFilled
	case active:
	case o.CancelExist && filled < size:
		status = banexg.OdStatusCanceled
	default:
		status = banexg.OdStatusFilled
	}
	var fee *banexg.Fee
	if o.Fee != 0 {
		fee = &banexg.Fee{Currency: o.FeeCurrency, Cost: float64(o.Fee)}
	}
	return &banexg.Order{
		Info:                info,
		ID:                  o.Id,
		ClientOrderID:       o.ClientOid,
		Timestamp:           int64(o.CreatedAt),
		LastUpdateTimestamp: updated,
		Status:              status,
		Symbol:              symbol,
		Type:                o.Type,
		TimeInForce:         o.TimeInForce,
		PositionSide:        posSide,
		Side:                o.Side,
		Price:               float64(o.Price),
		Average:             avg,
		Amount:              size,
		Filled:              filled,
		Remaining:           math.Max(size-filled, 0),
		TriggerPrice:        float64(o.StopPrice),
		Cost:                cost,
		PostOnly:            o.PostOnly,
		ReduceOnly:          o.ReduceOnly,
		Fee:                 fee,
	}
}
