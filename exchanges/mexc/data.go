package mexc

// HostRest serves spot (api/v3) and futures (api/v1) REST on one domain.
const (
	HostRest   = "rest"
	HostWsSpot = "wsSpot" // wss://wbs-api.mexc.com/ws (protobuf frames)
	HostWsFut  = "wsFut"  // wss://contract.mexc.com/edge (JSON frames)
)

// Futures order side (the wire `side` field).
const (
	FutSideOpenLong   = 1
	FutSideCloseShort = 2
	FutSideOpenShort  = 3
	FutSideCloseLong  = 4
)

// Futures order types and open (margin) types.
const (
	FutTypeLimit    = 1
	FutTypePostOnly = 2
	FutTypeIOC      = 3
	FutTypeFOK      = 4
	FutTypeMarket   = 5
	FutOpenIsolated = 1
	FutOpenCross    = 2
	FutPosLong      = 1
	FutPosShort     = 2
	futPosClosed    = 3 // state of a pushed position that was closed
)

// Spot order types.
const (
	SpotTypeLimit      = "LIMIT"
	SpotTypeMarket     = "MARKET"
	SpotTypeLimitMaker = "LIMIT_MAKER"
	SpotTypeIOC        = "IMMEDIATE_OR_CANCEL"
	SpotTypeFOK        = "FILL_OR_KILL"
)

const (
	MethodSpotGetInfo       = "spotGetInfo"
	MethodSpotGetTicker24h  = "spotGetTicker24h"
	MethodSpotGetDepth      = "spotGetDepth"
	MethodSpotGetKlines     = "spotGetKlines"
	MethodSpotGetAccount    = "spotGetAccount"
	MethodSpotPostOrder     = "spotPostOrder"
	MethodSpotGetOrder      = "spotGetOrder"
	MethodSpotDelOrder      = "spotDelOrder"
	MethodSpotGetOpenOrders = "spotGetOpenOrders"
	MethodSpotGetAllOrders  = "spotGetAllOrders"
	MethodSpotGetMyTrades   = "spotGetMyTrades"
	MethodSpotPostListenKey = "spotPostListenKey"
	MethodSpotPutListenKey  = "spotPutListenKey"
	MethodSpotDelListenKey  = "spotDelListenKey"

	MethodFutGetDetail       = "futGetDetail"
	MethodFutGetTicker       = "futGetTicker"
	MethodFutGetDepth        = "futGetDepth"
	MethodFutGetKline        = "futGetKline"
	MethodFutGetFairKline    = "futGetFairKline"
	MethodFutGetIndexKline   = "futGetIndexKline"
	MethodFutGetFunding      = "futGetFunding"
	MethodFutGetFundings     = "futGetFundings"
	MethodFutGetFundingHist  = "futGetFundingHist"
	MethodFutGetAssets       = "futGetAssets"
	MethodFutGetPositions    = "futGetPositions"
	MethodFutPostOrder       = "futPostOrder"
	MethodFutPostCancel      = "futPostCancel"
	MethodFutPostCancelExt   = "futPostCancelExt"
	MethodFutPostChangeLimit = "futPostChangeLimit"
	MethodFutGetOrder        = "futGetOrder"
	MethodFutGetOrderExt     = "futGetOrderExt"
	MethodFutGetOpenOrders   = "futGetOpenOrders"
	MethodFutGetHistOrders   = "futGetHistOrders"
	MethodFutGetDeals        = "futGetDeals"
	MethodFutPostLeverage    = "futPostLeverage"
)

// pageSize is the page size used for listings that page by number (futures max 100).
const (
	pageSize = 100
	maxPages = 50 // bounds a listing whose server keeps returning full pages
)

var (
	// spotTimeFrames maps banexg timeframes to the spot kline interval enum.
	spotTimeFrames = map[string]string{"1m": "1m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "60m",
		"4h": "4h", "8h": "8h", "1d": "1d", "1w": "1W", "1M": "1M"}
	// futTimeFrames maps banexg timeframes to the futures kline interval enum.
	futTimeFrames = map[string]string{"1m": "Min1", "5m": "Min5", "15m": "Min15", "30m": "Min30", "1h": "Min60",
		"4h": "Hour4", "8h": "Hour8", "1d": "Day1", "1w": "Week1", "1M": "Month1"}
)

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
