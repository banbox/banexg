package banexg

import "reflect"

// HasApi reports whether the venue has method key (an Api* constant or any capability method name) on market:
// what the adapter implements (Self, set by its constructor), minus the exceptions it declares in Has.
func (e *Exchange) HasApi(key, market string) bool {
	if val, ok := e.Has[market][key]; ok {
		return val != HasFail
	}
	if market != "" {
		return e.HasApi(key, "")
	}
	if key == ApiFetchCurrencies {
		return e.FetchCurrencies != nil
	}
	return e.Self != nil && reflect.ValueOf(e.Self).MethodByName(key).IsValid()
}

const (
	HasFail = 1 << iota
	HasOk
)

const (
	ApiFetchTicker           = "FetchTicker"
	ApiFetchTickers          = "FetchTickers"
	ApiLoadLeverageBrackets  = "LoadLeverageBrackets"
	ApiFetchCurrencies       = "FetchCurrencies"
	ApiGetLeverage           = "GetLeverage"
	ApiFetchOHLCV            = "FetchOHLCV"
	ApiFetchOrderBook        = "FetchOrderBook"
	ApiFetchOrder            = "FetchOrder"
	ApiFetchOrders           = "FetchOrders"
	ApiFetchBalance          = "FetchBalance"
	ApiFetchAccountPositions = "FetchAccountPositions"
	ApiFetchPositions        = "FetchPositions"
	ApiFetchOpenOrders       = "FetchOpenOrders"
	ApiCreateOrder           = "CreateOrder"
	ApiEditOrder             = "EditOrder"
	ApiCancelOrder           = "CancelOrder"
	ApiSetLeverage           = "SetLeverage"
	ApiCalcMaintMargin       = "CalcMaintMargin"
	ApiWatchOrderBooks       = "WatchOrderBooks"
	ApiUnWatchOrderBooks     = "UnWatchOrderBooks"
	ApiWatchOHLCVs           = "WatchOHLCVs"
	ApiUnWatchOHLCVs         = "UnWatchOHLCVs"
	ApiWatchMarkPrices       = "WatchMarkPrices"
	ApiUnWatchMarkPrices     = "UnWatchMarkPrices"
	ApiWatchTrades           = "WatchTrades"
	ApiUnWatchTrades         = "UnWatchTrades"
	ApiWatchMyTrades         = "WatchMyTrades"
	ApiWatchBalance          = "WatchBalance"
	ApiWatchPositions        = "WatchPositions"
	ApiWatchAccountConfig    = "WatchAccountConfig"
	ApiFetchIncomeHistory    = "FetchIncomeHistory"
	ApiFetchMyTrades         = "FetchMyTrades"
	ApiApproveAgent          = "ApproveAgent"
	ApiWithdraw              = "Withdraw"
)
