package binance

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// algoMethod picks the fapi (USD-M) or dapi (COIN-M) algo route by contract side.
func algoMethod(linear bool, fapiMethod, dapiMethod string) string {
	if linear {
		return fapiMethod
	}
	return dapiMethod
}

func isAlgoMarketType(marketType string) bool {
	return marketType == banexg.MarketLinear || marketType == banexg.MarketInverse
}

// errAlgoQueryNotSupport: COIN-M docs only list POST/DELETE algoOrder and GET openAlgoOrders.
func errAlgoQueryNotSupport(market *banexg.Market) *errs.Error {
	if market.Linear {
		return nil
	}
	return errs.NewMsg(errs.CodeNotSupport, "COIN-M algo order single/history query is not provided by Binance, use FetchOpenOrders with algoOrder")
}

func (e *Binance) createAlgoOrder(market *banexg.Market, args map[string]interface{}, tryNum int) (*banexg.Order, *errs.Error) {
	utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	args["symbol"] = market.ID
	args["algoType"] = "CONDITIONAL"
	if v, ok := args["newClientOrderId"]; ok {
		args["clientAlgoId"] = v
		delete(args, "newClientOrderId")
	}
	if v, ok := args["stopPrice"]; ok {
		args["triggerPrice"] = v
		delete(args, "stopPrice")
	}

	if utils.GetMapVal(args, banexg.ParamClosePosition, false) {
		delete(args, "quantity")
		delete(args, banexg.ParamReduceOnly)
	}
	// Convert boolean params to string if necessary
	banexg.SetBoolArg(args, banexg.ParamClosePosition, banexg.BoolLower)
	banexg.SetBoolArg(args, banexg.ParamReduceOnly, banexg.BoolLower)
	banexg.SetBoolArg(args, ParamPriceProtect, banexg.BoolUpper)

	if _, ok := args[ParamPriceMatch]; ok {
		delete(args, "price")
	}
	if v, ok := args[banexg.ParamActivationPrice]; ok {
		if val, ok := v.(float64); ok && val > 0 {
			if pStr, err := e.PrecPrice(market, val); err == nil {
				args[banexg.ParamActivationPrice] = pStr
			}
		}
		// the algo endpoint names it activatePrice; activationPrice is silently ignored
		args["activatePrice"] = args[banexg.ParamActivationPrice]
		delete(args, banexg.ParamActivationPrice)
	}

	rsp := e.RequestApiRetry(context.Background(), algoMethod(market.Linear, MethodFapiPrivatePostAlgoOrder, MethodDapiPrivatePostAlgoOrder), args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	od, err := parseOrder[*AlgoOrder](mapSymbol, rsp)
	if err == nil {
		e.addNewAlgoOrder(od.ID, od.ClientOrderID)
	}
	return od, err
}

// algoVisibleDelay bounds how long after its creation the venue may still answer "does not exist" for an algo order
// (seen up to 3.7s).
const algoVisibleDelay = 10 * time.Second

func (e *Binance) addNewAlgoOrder(keys ...string) {
	e.algoOrderLock.Lock()
	defer e.algoOrderLock.Unlock()
	if e.newAlgoOrders == nil {
		e.newAlgoOrders = map[string]time.Time{}
	}
	maps.DeleteFunc(e.newAlgoOrders, func(_ string, at time.Time) bool { return time.Since(at) > algoVisibleDelay })
	for _, key := range keys {
		if key != "" {
			e.newAlgoOrders[key] = time.Now()
		}
	}
}

func (e *Binance) isNewAlgoOrder(key string) bool {
	e.algoOrderLock.Lock()
	defer e.algoOrderLock.Unlock()
	at, ok := e.newAlgoOrders[key]
	return ok && time.Since(at) <= algoVisibleDelay
}

func (e *Binance) fetchAlgoOrder(market *banexg.Market, id, clientOrderId string, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	if err := errAlgoQueryNotSupport(market); err != nil {
		return nil, err
	}
	if clientOrderId != "" {
		args["clientAlgoId"] = clientOrderId
	} else {
		if id == "" {
			return nil, errs.NewMsg(errs.CodeParamRequired, "FetchOrder needs an order id or %s", banexg.ParamClientOrderId)
		}
		if strings.HasPrefix(id, "algo:") {
			id = id[5:]
		}
		args["algoId"] = id
	}
	tryNum := e.GetRetryNum("FetchOrder", 1)
	// the request consumes args
	key := clientOrderId
	if key == "" {
		key = "algo:" + id
	}
	rsp := e.RequestApiRetry(context.Background(), MethodFapiPrivateGetAlgoOrder, args, tryNum)
	if rsp.Error != nil {
		if rsp.Error.Code == errs.CodeOrderNotFound && e.isNewAlgoOrder(key) {
			return nil, errs.NewMsg(errs.CodeExecutionUnknown, "binance does not show the new algo order %s yet, query again later: %s", key, rsp.Error.Message())
		}
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		market := e.MarketByID(mid, banexg.MarketLinear)
		return market.Symbol
	}
	return parseOrder[*AlgoOrder](mapSymbol, rsp)
}

func (e *Binance) fetchAlgoOrders(args map[string]interface{}, market *banexg.Market) ([]*banexg.Order, *errs.Error) {
	if err := errAlgoQueryNotSupport(market); err != nil {
		return nil, err
	}
	tryNum := e.GetRetryNum("FetchOrders", 1)
	rsp := e.RequestApiRetry(context.Background(), MethodFapiPrivateGetAllAlgoOrders, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol = func(mid string) string {
		return market.Symbol
	}
	return parseOrders[*AlgoOrder](mapSymbol, rsp)
}

func (e *Binance) fetchAlgoOpenOrders(args map[string]interface{}, marketType string, market *banexg.Market) ([]*banexg.Order, *errs.Error) {
	if market != nil {
		args["symbol"] = market.ID
	}
	tryNum := e.GetRetryNum("FetchOpenOrders", 1)
	rsp := e.RequestApiRetry(context.Background(), algoMethod(marketType == banexg.MarketLinear, MethodFapiPrivateGetOpenAlgoOrders, MethodDapiPrivateGetOpenAlgoOrders), args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var mapSymbol func(mid string) string
	if market != nil {
		mapSymbol = func(mid string) string {
			return market.Symbol
		}
	} else {
		var marketMap = make(map[string]*banexg.Market)
		mapSymbol = func(mid string) string {
			if market, ok := marketMap[mid]; ok {
				return market.Symbol
			}
			market := e.MarketByID(mid, marketType)
			marketMap[mid] = market
			return market.Symbol
		}
	}
	return parseOrders[*AlgoOrder](mapSymbol, rsp)
}

func (e *Binance) cancelAlgoOrder(id string, clientOrderId string, market *banexg.Market) (*banexg.Order, *errs.Error) {
	args := make(map[string]interface{})
	args["symbol"] = market.ID
	if clientOrderId != "" {
		args["clientAlgoId"] = clientOrderId
	} else {
		if strings.HasPrefix(id, "algo:") {
			id = id[5:]
		}
		args["algoId"] = id
	}
	method := algoMethod(market.Linear, MethodFapiPrivateDeleteAlgoOrder, MethodDapiPrivateDeleteAlgoOrder)
	tryNum := e.GetRetryNum("CancelAlgoOrder", 0)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var data = new(DeleteAlgoOrderRsp)
	_, err := utils.UnmarshalStringMap(rsp.Content, &data)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	if data.Code != "200" {
		return nil, errs.NewMsg(errs.CodeServerError, "cancel algo order failed: %s", data.Msg)
	}
	return &banexg.Order{
		ID:            fmt.Sprintf("algo:%d", data.AlgoId),
		ClientOrderID: data.ClientAlgoId,
		Status:        banexg.OdStatusCanceled,
		Symbol:        market.Symbol,
	}, nil
}
