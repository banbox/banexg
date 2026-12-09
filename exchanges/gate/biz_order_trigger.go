package gate

import (
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Price-triggered orders (Gate "price_orders") implement stop-loss / take-profit and are always reduce-only
// on futures. Their ids carry the "algo:" prefix; pass that id (or banexg.ParamAlgoOrder) to FetchOrder/CancelOrder.

const defTrigExpiration = 2592000 // seconds (30 days), override with params["expiration"]

// trigGeq reports whether the trigger fires when price rises to the trigger price.
// A sell stop-loss fires on a fall; a sell take-profit and a buy stop-loss fire on a rise.
func trigGeq(side string, isStopLoss bool) bool {
	return (side == banexg.OdSideSell) != isStopLoss
}

// trigType names the order type of a triggered order.
func trigType(isStopLoss, isMarket bool) string {
	switch {
	case isStopLoss && isMarket:
		return banexg.OdTypeStopMarket
	case isStopLoss:
		return banexg.OdTypeStopLimit
	case isMarket:
		return banexg.OdTypeTakeProfitMarket
	}
	return banexg.OdTypeTakeProfitLimit
}

// triggerPriceTypes maps ParamTriggerBy to Gate's futures price_type, default the last price.
var triggerPriceTypes = map[string]int{"": 0, banexg.TriggerByLast: 0, banexg.TriggerByMark: 1, banexg.TriggerByIndex: 2}

// createTrigOrder places a price-triggered order; Gate gives these no custom client id.
func (e *Gate) createTrigOrder(market *banexg.Market, odType, side string, amount, price float64, o *banexg.OrderOpts,
	args map[string]interface{}, trigPrice float64, isTP bool) (*banexg.Order, *errs.Error) {
	isSL := !isTP
	trigStr, err := e.priceStr(market, trigPrice)
	if err != nil {
		return nil, err
	}
	isMarket := banexg.IsMarketOrder(odType)
	// the placed order is GTC when limit and IOC when market, nothing else can be chosen
	if tif := o.TimeInForce; o.PostOnly || tif != "" && tif != banexg.TimeInForceGTC && !(isMarket && tif == banexg.TimeInForceIOC) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "gate trigger orders do not support postOnly or timeInForce %s", tif)
	}
	priceType, ok := triggerPriceTypes[o.TriggerBy]
	if !ok {
		return nil, errs.NewMsg(errs.CodeNotSupport, "gate triggerBy must be last, mark or index, got %s", o.TriggerBy)
	}
	expiration := utils.PopMapVal(args, "expiration", defTrigExpiration)
	geq := trigGeq(side, isSL)
	trigger := map[string]interface{}{"price": trigStr, "expiration": expiration}
	var res *banexg.Order
	if market.Spot {
		putType := banexg.OdTypeLimit
		if isMarket {
			putType = banexg.OdTypeMarket
		}
		amt, err := e.spotAmount(market, putType, side, amount, price, o.Cost)
		if err != nil {
			return nil, err
		}
		trigger["rule"] = map[bool]string{true: ">=", false: "<="}[geq]
		put := map[string]interface{}{"side": side, "amount": amt, "account": "normal", "type": putType, "price": "0", "time_in_force": TifIOC}
		if !isMarket {
			put["time_in_force"] = TifGTC
			if put["price"], err = e.priceStr(market, price); err != nil {
				return nil, err
			}
		}
		if err = e.spotAcct(args); err != nil {
			return nil, err
		}
		if v := utils.PopMapVal(args, banexg.ParamAccountType, ""); v != "" && v != "spot" { // trigger orders call classic spot "normal"
			put["account"] = v
		}
		body := mergeArgs(args, map[string]interface{}{"market": market.ID, "trigger": trigger, "put": put})
		placed, _, err := banexg.RequestItem[idResp](e.Exchange, "CreateOrder", MethodSpotPostPriceOrder, body)
		if err != nil {
			return nil, err
		}
		res = &banexg.Order{ID: AlgoIdPrefix + placed.Id.String(), Symbol: market.Symbol, Side: side}
	} else {
		settle, err := settleOf(market)
		if err != nil {
			return nil, err
		}
		size, err := e.futSize(market, side, amount)
		if err != nil {
			return nil, err
		}
		trigger["rule"] = map[bool]int{true: 1, false: 2}[geq]
		trigger["strategy_type"], trigger["price_type"] = 0, priceType
		initial := map[string]interface{}{"contract": market.ID, sizeKey(size): size, "price": "0", "tif": TifIOC, "reduce_only": true}
		if !isMarket {
			initial["tif"] = TifGTC
			if initial["price"], err = e.priceStr(market, price); err != nil {
				return nil, err
			}
		}
		futPosArgs(initial, side, o)
		body := mergeArgs(args, map[string]interface{}{"settle": settle, "initial": initial, "trigger": trigger})
		placed, _, err := banexg.RequestItem[idResp](e.Exchange, "CreateOrder", MethodFutPostPriceOrder, body)
		if err != nil {
			return nil, err
		}
		res = &banexg.Order{ID: AlgoIdPrefix + placed.Id.String(), Symbol: market.Symbol, Side: side}
	}
	res.Type, res.Amount, res.Price, res.TriggerPrice, res.Status = trigType(isSL, isMarket), amount, price, trigPrice, banexg.OdStatusOpen
	res.ReduceOnly = !market.Spot // futures trigger orders are always reduce-only
	if isSL {
		res.StopLossPrice = trigPrice
	} else {
		res.TakeProfitPrice = trigPrice
	}
	return res, nil
}

// mergeArgs adds fixed fields over the caller's remaining raw params.
func mergeArgs(args, fixed map[string]interface{}) map[string]interface{} {
	for k, v := range fixed {
		args[k] = v
	}
	return args
}

// trigStatus maps Gate trigger order status (futures: status+finish_as, spot: status only).
func trigStatus(status, finishAs string) string {
	switch {
	case status == "open" || status == "inactive":
		return banexg.OdStatusOpen
	case finishAs == "expired" || status == "expired":
		return banexg.OdStatusExpired
	case finishAs == "failed" || status == "failed" || status == "invalid":
		return banexg.OdStatusRejected
	case finishAs == "succeeded" || status == "finish":
		return banexg.OdStatusFilled
	}
	return banexg.OdStatusCanceled
}

func parseFutTrigOrder(e *Gate, o *FutTrigOrder, info *banexg.Info, market *banexg.Market) *banexg.Order {
	symbol, mul := o.Initial.Contract, banexg.SizeMul(market)
	if market != nil {
		symbol = market.Symbol
	}
	size := float64(o.Initial.Size)
	side := banexg.OdSideBuy
	if size < 0 {
		side = banexg.OdSideSell
	}
	isSL := trigGeq(side, true) == (o.Trigger.Rule == 1)
	order := &banexg.Order{
		Info:         info,
		ID:           AlgoIdPrefix + o.Id.String(),
		Timestamp:    secToMs(o.CreateTime),
		Status:       trigStatus(o.Status, o.FinishAs),
		Symbol:       symbol,
		Type:         trigType(isSL, o.Initial.Price == 0),
		Side:         side,
		Price:        float64(o.Initial.Price),
		Amount:       math.Abs(size) * mul,
		TriggerPrice: float64(o.Trigger.Price),
		ReduceOnly:   o.Initial.ReduceOnly || o.Initial.IsReduceOnly,
	}
	setTrigPrice(order, isSL)
	return order
}

func parseSpotTrigOrder(e *Gate, o *SpotTrigOrder, info *banexg.Info) *banexg.Order {
	symbol := e.SymbolByID(o.Market, banexg.MarketSpot)
	isSL := trigGeq(o.Put.Side, true) == (o.Trigger.Rule == ">=")
	order := &banexg.Order{
		Info:         info,
		ID:           AlgoIdPrefix + o.Id.String(),
		Timestamp:    int64(o.Ctime) * 1000,
		Status:       trigStatus(o.Status, ""),
		Symbol:       symbol,
		Type:         trigType(isSL, o.Put.Type == banexg.OdTypeMarket),
		Side:         o.Put.Side,
		Price:        float64(o.Put.Price),
		Amount:       float64(o.Put.Amount),
		TriggerPrice: float64(o.Trigger.Price),
	}
	setTrigPrice(order, isSL)
	return order
}

func setTrigPrice(o *banexg.Order, isSL bool) {
	if isSL {
		o.StopLossPrice = o.TriggerPrice
	} else {
		o.TakeProfitPrice = o.TriggerPrice
	}
}
