package bitget

import "github.com/banbox/banexg"

const (
	HostPublic    = "public"
	HostPrivate   = "private"
	HostWsPublic  = "ws_public"
	HostWsPrivate = "ws_private"
)

// Bitget productType values (the demo trading ones carry an "s" prefix: susdt-futures, ...)
const (
	ProdUsdtFutures = "usdt-futures"
	ProdUsdcFutures = "usdc-futures"
	ProdCoinFutures = "coin-futures"
	InstTypeSpot    = "SPOT"
)

// Bitget WebSocket channel names
const (
	WsChanBooks    = "books"
	WsChanTrade    = "trade"
	WsChanTicker   = "ticker"
	WsChanCandle   = "candle"
	WsChanAccount  = "account"
	WsChanPosition = "positions"
	WsChanOrders   = "orders"
)

// Plan order (trigger / take profit / stop loss) types of the mix plan endpoints
const (
	PlanNormal     = "normal_plan"
	PlanTrack      = "track_plan"
	PlanProfitLoss = "profit_loss"
	PlanProfit     = "profit_plan"
	PlanLoss       = "loss_plan"
)

// AlgoIDPrefix marks ids of plan orders so that CancelOrder/FetchOrder can route them
const AlgoIDPrefix = "algo:"

var (
	// timeFrameMap are the futures granularity names; spot differs for minutes/hours/days.
	// Bitget's plain 6H and longer candles open on UTC+8 boundaries; the *utc names open on UTC ones.
	timeFrameMap = map[string]string{
		"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m",
		"1h": "1H", "4h": "4H", "6h": "6Hutc", "12h": "12Hutc",
		"1d": "1Dutc", "3d": "3Dutc", "1w": "1Wutc", "1M": "1Mutc",
	}
	spotTimeFrameMap = map[string]string{
		"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min",
		"1h": "1h", "4h": "4h", "6h": "6Hutc", "12h": "12Hutc",
		"1d": "1Dutc", "3d": "3Dutc", "1w": "1Wutc", "1M": "1Mutc",
	}

	orderStatusMap = map[string]string{
		"live":             banexg.OdStatusOpen,
		"new":              banexg.OdStatusOpen,
		"not_trigger":      banexg.OdStatusOpen,
		"executing":        banexg.OdStatusOpen,
		"init":             banexg.OdStatusOpen,
		"partially_filled": banexg.OdStatusPartFilled,
		"partial_fill":     banexg.OdStatusPartFilled,
		"filled":           banexg.OdStatusFilled,
		"executed":         banexg.OdStatusFilled,
		"cancelled":        banexg.OdStatusCanceled,
		"canceled":         banexg.OdStatusCanceled,
		"fail_execute":     banexg.OdStatusRejected,
		"fail_trigger":     banexg.OdStatusRejected,
	}
)

const (
	MethodSpotGetSymbols          = "spotGetSymbols"
	MethodMixGetContracts         = "mixGetContracts"
	MethodSpotGetTickers          = "spotGetTickers"
	MethodMixGetTicker            = "mixGetTicker"
	MethodMixGetTickers           = "mixGetTickers"
	MethodSpotGetCandles          = "spotGetCandles"
	MethodSpotGetHistoryCandles   = "spotGetHistoryCandles"
	MethodMixGetCandles           = "mixGetCandles"
	MethodMixGetHistoryCandles    = "mixGetHistoryCandles"
	MethodMixGetHistoryMarkCandle = "mixGetHistoryMarkCandles"
	MethodMixGetHistoryIdxCandle  = "mixGetHistoryIndexCandles"
	MethodSpotGetOrderbook        = "spotGetOrderbook"
	MethodMixGetMergeDepth        = "mixGetMergeDepth"
	MethodMixGetCurrentFundRate   = "mixGetCurrentFundRate"
	MethodMixGetHistoryFundRate   = "mixGetHistoryFundRate"
	MethodMixGetPositionLever     = "mixGetPositionLever"

	MethodSpotGetAssets      = "spotGetAssets"
	MethodMixGetAccounts     = "mixGetAccounts"
	MethodMixGetAccount      = "mixGetAccount"
	MethodMixGetAllPosition  = "mixGetAllPosition"
	MethodMixGetAccountBill  = "mixGetAccountBill"
	MethodSpotGetAccountBill = "spotGetAccountBills"

	MethodSpotPostPlaceOrder    = "spotPostPlaceOrder"
	MethodSpotPostCancelOrder   = "spotPostCancelOrder"
	MethodSpotPostCancelReplace = "spotPostCancelReplaceOrder"
	MethodSpotGetOrderInfo      = "spotGetOrderInfo"
	MethodSpotGetUnfilled       = "spotGetUnfilledOrders"
	MethodSpotGetHistoryOrders  = "spotGetHistoryOrders"
	MethodSpotGetFills          = "spotGetFills"
	MethodSpotPostPlanOrder     = "spotPostPlacePlanOrder"
	MethodSpotPostCancelPlan    = "spotPostCancelPlanOrder"
	MethodSpotGetPlanPending    = "spotGetCurrentPlanOrder"
	MethodSpotGetPlanHistory    = "spotGetHistoryPlanOrder"

	MethodMixPostPlaceOrder   = "mixPostPlaceOrder"
	MethodMixPostCancelOrder  = "mixPostCancelOrder"
	MethodMixPostModifyOrder  = "mixPostModifyOrder"
	MethodMixGetOrderDetail   = "mixGetOrderDetail"
	MethodMixGetOrdersPending = "mixGetOrdersPending"
	MethodMixGetOrdersHistory = "mixGetOrdersHistory"
	MethodMixGetFills         = "mixGetFills"
	MethodMixPostPlanOrder    = "mixPostPlacePlanOrder"
	MethodMixPostTpslOrder    = "mixPostPlaceTpslOrder"
	MethodMixPostCancelPlan   = "mixPostCancelPlanOrder"
	MethodMixGetPlanPending   = "mixGetOrdersPlanPending"
	MethodMixGetPlanHistory   = "mixGetOrdersPlanHistory"
	MethodMixPostSetLeverage  = "mixPostSetLeverage"
	MethodMixPostSetMarginMod = "mixPostSetMarginMode"
)

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
