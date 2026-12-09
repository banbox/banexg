package htx

import (
	"math"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

/*
Trigger orders.
  - Spot: a stop-limit order of the normal order API (type buy-stop-limit / sell-stop-limit[-fok], fields stop-price and
    operator gte/lte). It is a regular order that stays in state "created" until triggered, so query and cancel work
    like any other spot order. Trigger orders without a limit price (stop-market) are not offered by that API.
  - Contracts: V5 algo orders (/v5/algo/order), type trigger (params triggerPrice), sl (stopLossPrice), tp
    (takeProfitPrice). Their ids carry the "algo:" prefix; pass such an id (or params algoOrder) to
    FetchOrder/CancelOrder, and params algoOrder to FetchOpenOrders/FetchOrders to list algo orders instead.
*/

const (
	// AlgoIdPrefix marks the id of a contract algo order.
	AlgoIdPrefix = "algo:"

	algoTrigger = "trigger"
	algoSL      = "sl"
	algoTP      = "tp"
)

var algoKinds = []string{algoTrigger, algoSL, algoTP}

// trigSpec is the trigger of a CreateOrder call: the algo type and the trigger price.
type trigSpec struct {
	kind  string
	price float64
}

// trigOf returns the trigger given in the options, nil when there is none: a take profit (takeProfitPrice, or
// triggerPrice of a take_profit_* type), a stop loss (stopLossPrice) or a plain trigger (triggerPrice).
func trigOf(odType string, o *banexg.OrderOpts) (*trigSpec, *errs.Error) {
	price, isTP, err := o.OneTrigger(odType)
	switch {
	case err != nil || price == 0:
		return nil, err
	case isTP:
		return &trigSpec{algoTP, price}, nil
	case o.TriggerPrice != 0:
		return &trigSpec{algoTrigger, price}, nil
	}
	return &trigSpec{algoSL, price}, nil
}

// operator is the spot trigger direction: a sell fires on a fall (stop-loss) and a buy on a rise, take-profit reverses it.
func (t *trigSpec) operator(side string) string {
	return spotOperator(side, t.kind != algoTP)
}

func spotOperator(side string, stopLoss bool) string {
	if (side == banexg.OdSideSell) == stopLoss {
		return "lte"
	}
	return "gte"
}

// trigType names the order type of a trigger order of an algo kind.
func trigType(kind string, isMarket bool) string {
	switch {
	case kind == algoTP && isMarket:
		return banexg.OdTypeTakeProfitMarket
	case kind == algoTP:
		return banexg.OdTypeTakeProfitLimit
	case isMarket:
		return banexg.OdTypeStopMarket
	}
	return banexg.OdTypeStopLimit
}

func setTrigPrices(o *banexg.Order, kind string) {
	switch kind {
	case algoSL:
		o.StopLossPrice = o.TriggerPrice
	case algoTP:
		o.TakeProfitPrice = o.TriggerPrice
	}
}

// spotStopType builds the spot trigger order type; only limit orders can be triggered.
func spotStopType(side, odType string, price float64, o *banexg.OrderOpts) (string, *errs.Error) {
	switch {
	case banexg.IsMarketOrder(odType):
		return "", errs.NewMsg(errs.CodeNotSupport, "htx spot trigger orders need a limit price (stop-limit)")
	case o.PostOnly || o.TimeInForce == banexg.TimeInForceIOC:
		return "", errs.NewMsg(errs.CodeNotSupport, "htx spot trigger orders support GTC and FOK only")
	case o.TimeInForce == banexg.TimeInForceFOK:
		return side + "-stop-limit-fok", nil
	}
	return side + "-stop-limit", nil
}

// spotTrigKind derives the algo kind of a spot stop order from its operator (no operator: generic trigger).
func spotTrigKind(side, operator string) string {
	switch operator {
	case "":
		return algoTrigger
	case spotOperator(side, true):
		return algoSL
	}
	return algoTP
}

// createAlgo places a V5 contract algo order; body already holds the fields shared with normal orders.
func (e *HTX) createAlgo(odType string, price float64, postOnly bool, trig *trigSpec, body map[string]interface{}) (string, *errs.Error) {
	if postOnly {
		return "", errs.NewMsg(errs.CodeNotSupport, "htx contract trigger orders cannot be post-only")
	}
	trigKey, priceKey := "trigger_price", "price"
	if trig.kind != algoTrigger {
		trigKey, priceKey = trig.kind+"_trigger_price", trig.kind+"_order_price"
	}
	body["type"], body[trigKey] = trig.kind, utils.FmtFloat(trig.price)
	if !banexg.IsMarketOrder(odType) {
		body[priceKey] = utils.FmtFloat(price)
	}
	res, err := reqData[[]struct {
		AlgoId utils.Str `json:"algo_id"`
	}](e, "CreateOrder", MethodLinPostAlgo, body)
	if err != nil {
		return "", err
	}
	if len(res) == 0 || res[0].AlgoId == "" {
		return "", errs.NewMsg(errs.CodeExchangeError, "htx returned no algo id")
	}
	return string(res[0].AlgoId), nil
}

// algoParams reports whether the call is about a contract algo order (id prefix or params algoOrder) and strips the id.
func algoParams(id string, args map[string]interface{}) (string, bool) {
	flag := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	if strings.HasPrefix(id, AlgoIdPrefix) {
		return strings.TrimPrefix(id, AlgoIdPrefix), true
	}
	return id, flag
}

// cancelAlgo cancels one algo order by algo id or client id.
func (e *HTX) cancelAlgo(market *banexg.Market, id, cid string, args map[string]interface{}) *errs.Error {
	item := map[string]interface{}{"contract_code": market.ID}
	if id != "" {
		item["algo_id"] = id
	} else {
		item["algo_client_order_id"] = cid
	}
	res, err := reqData[[]struct {
		Code    utils.Str `json:"code"`
		Message string    `json:"message"`
	}](e, "CancelOrder", MethodLinCancelAlgo, banexg.AccParams(args, paramBody, []interface{}{item}))
	if err != nil {
		return err
	}
	for _, r := range res {
		if r.Code != "" && r.Code != "200" && r.Code != "0" {
			return newError(string(r.Code), r.Message)
		}
	}
	return nil
}

// fetchAlgo queries an algo order; the endpoint needs the algo type, so each type is tried until one finds it.
func (e *HTX) fetchAlgo(market *banexg.Market, id, cid string, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	var lastErr *errs.Error
	for _, kind := range algoKinds {
		q := banexg.AccParams(args, "type", kind)
		if id != "" {
			q["algo_id"] = id
		} else {
			q["algo_client_order_id"] = cid
		}
		items, infos, err := reqList[linAlgo](e, "FetchOrder", MethodLinGetAlgo, q)
		if err == nil && len(items) > 0 {
			return parseAlgoOrder(e, items[0], infos[0]), nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errs.NewMsg(errs.CodeOrderNotFound, "htx algo order not found: %s%s", id, cid)
	}
	return nil, lastErr
}

// listAlgo lists algo orders of every type: open ones, or finished ones (triggered or canceled) in a time window.
func (e *HTX) listAlgo(market *banexg.Market, since, until int64, limit int, states string, open bool, args map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	method := MethodLinGetAlgoOpens
	if !open {
		method = MethodLinGetAlgoHistory
		if states == "" {
			states = "effective,canceled"
		}
	}
	var res []*banexg.Order
	for _, kind := range algoKinds {
		q := banexg.AccParams(args, "type", kind, "limit", maxPageLinear)
		if limit > 0 {
			q["limit"] = min(limit, maxPageLinear)
		}
		if market != nil {
			q["contract_code"] = market.ID
		}
		if !open {
			q["states"] = states
			if since > 0 {
				q["start_time"] = since
			}
			if until > 0 {
				q["end_time"] = until
			}
		}
		items, infos, err := reqList[linAlgo](e, "FetchOrders", method, q)
		if err != nil {
			return nil, err
		}
		for i, it := range items {
			res = append(res, parseAlgoOrder(e, it, infos[i]))
		}
	}
	return res, nil
}

// algoStatus maps algo order states: active is waiting, effective means the trigger fired and the real order was placed.
func algoStatus(state string) string {
	switch state {
	case "active", "new":
		return banexg.OdStatusOpen
	case "effective":
		return banexg.OdStatusFilled
	case "canceled":
		return banexg.OdStatusCanceled
	case "failed", "rejected":
		return banexg.OdStatusRejected
	}
	return state
}

func parseAlgoOrder(e *HTX, o *linAlgo, info *banexg.Info) *banexg.Order {
	market := e.MarketByID(o.Code, banexg.MarketLinear)
	symbol, mul := o.Code, banexg.SizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	trig, price := float64(o.TriggerPrice), float64(o.Price)
	switch o.Type {
	case algoTP:
		trig, price = float64(o.TpTrigger), float64(o.TpPrice)
	case algoSL:
		trig, price = float64(o.SlTrigger), float64(o.SlPrice)
	}
	ts := int64(o.Created)
	od := &banexg.Order{
		Info: info, ID: AlgoIdPrefix + string(o.AlgoId), ClientOrderID: string(o.ClientId), Timestamp: ts, LastUpdateTimestamp: int64(o.Updated),
		Datetime: time.UnixMilli(ts).UTC().Format(time.RFC3339), Status: algoStatus(string(o.State)), Symbol: symbol,
		Type: trigType(o.Type, price <= 0), TimeInForce: strings.ToUpper(o.Tif), PositionSide: linPosSide(o.PosSide), Side: o.Side,
		Price: price, Amount: float64(o.Volume) * mul, TriggerPrice: trig,
		ReduceOnly: o.Type != algoTrigger || o.ReduceOnly == "true" || o.ReduceOnly == "1",
	}
	od.Remaining = math.Max(0, od.Amount)
	setTrigPrices(od, o.Type)
	return od
}
