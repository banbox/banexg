package bingx

import "github.com/banbox/banexg"

// Host keys: spot and swap REST share one domain; each product has its own websocket endpoint.
const (
	HostRest     = "rest"
	HostWsSpot   = "ws_spot"
	HostWsLinear = "ws_linear"
)

const (
	MethodSpotGetSymbols    = "spotGetSymbols"
	MethodSpotGetTicker     = "spotGetTicker"
	MethodSpotGetHisKline   = "spotGetHisKline"
	MethodSpotGetKline      = "spotGetKline"
	MethodSpotGetDepth      = "spotGetDepth"
	MethodSpotGetBalance    = "spotGetBalance"
	MethodSpotPostOrder     = "spotPostOrder"
	MethodSpotCancelOrder   = "spotCancelOrder"
	MethodSpotGetOrder      = "spotGetOrder"
	MethodSpotGetOpenOrders = "spotGetOpenOrders"
	MethodSpotGetHistory    = "spotGetHistoryOrders"
	MethodSpotGetMyTrades   = "spotGetMyTrades"

	MethodLinGetContracts = "linGetContracts"
	MethodLinGetTicker    = "linGetTicker"
	MethodLinGetKline     = "linGetKline"
	MethodLinGetMarkKline = "linGetMarkKline"
	MethodLinGetDepth     = "linGetDepth"
	MethodLinGetPremium   = "linGetPremiumIndex"
	MethodLinGetFundHist  = "linGetFundingHistory"
	MethodLinGetBalance   = "linGetBalance"
	MethodLinGetPositions = "linGetPositions"
	MethodLinGetPosMode   = "linGetPositionMode"
	MethodLinPostPosMode  = "linPostPositionMode"
	MethodLinPostLeverage = "linPostLeverage"
	MethodLinPostMargin   = "linPostMarginType"
	MethodLinPostOrder    = "linPostOrder"
	MethodLinCancelOrder  = "linCancelOrder"
	MethodLinGetOrder     = "linGetOrder"
	MethodLinGetOpens     = "linGetOpenOrders"
	MethodLinGetHistory   = "linGetHistoryOrders"
	MethodLinGetFills     = "linGetFillHistory"
	MethodLinPostAmend    = "linPostAmend"

	MethodPostListenKey = "postListenKey"
	MethodPutListenKey  = "putListenKey"
)

const (
	// ParamStatus filters spot history orders (FILLED/CANCELED/FAILED).
	ParamStatus = "status"
	// banexg.ParamCurrency picks the settlement currency (USDT/USDC) of swap order/fill history queries.

	// maxClientIdLen is the documented client order id limit (1-40 chars).
	maxClientIdLen = 40
	maxPageSpot    = 100
	maxPageLinear  = 1000
	day7           = 7 * 24 * 3600 * 1000
)

// BingX order status words, spelled both with and without underscore in the documentation.
const (
	stNew       = "NEW"
	stPending   = "PENDING"
	stPartially = "PARTIALLY_FILLED"
	stFilled    = "FILLED"
	stCanceled  = "CANCELED"
	stFailed    = "FAILED"
)

var (
	// timeFrameMap maps banexg timeframes to BingX intervals of the REST kline endpoints (and swap websocket).
	timeFrameMap = map[string]string{
		"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "2h": "2h", "4h": "4h",
		"6h": "6h", "8h": "8h", "12h": "12h", "1d": "1d", "3d": "3d", "1w": "1w", "1M": "1M",
	}
	// spotWsFrames are the spot websocket kline intervals (`BTC-USDT@kline_1min`).
	spotWsFrames = map[string]string{
		"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "60min", "1d": "1day",
	}
)

// workingTypes maps ParamTriggerBy to BingX workingType.
var workingTypes = map[string]string{banexg.TriggerByLast: "CONTRACT_PRICE", banexg.TriggerByMark: "MARK_PRICE", banexg.TriggerByIndex: "INDEX_PRICE"}

const (
	maxKlineRows    = 1000 // swap and spot v2 klines: 1h and longer are cut to 1000 rows
	maxHisKlineRows = 1000 // spot history klines
	hourMS          = int64(3600 * 1000)
	spotRecentMS    = int64(5 * 24 * 3600 * 1000)
)
