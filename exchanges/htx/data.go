package htx

// Host keys: spot and contract REST live on different domains; each has its own public ws feed.
const (
	HostSpot      = "spot"
	HostLinear    = "linear"
	HostWsSpot    = "ws_spot"
	HostWsLinear  = "ws_linear"
	HostWsInverse = "ws_inverse"
	HostWsSpotPri = "ws_spot_private"
	// HostWsLinearPri is the V5 contract notification stream (orders, positions, account).
	HostWsLinearPri = "ws_linear_private"
)

const (
	MethodSpotGetSymbols    = "spotGetSymbols"
	MethodSpotGetTickers    = "spotGetTickers"
	MethodSpotGetKline      = "spotGetKline"
	MethodSpotGetDepth      = "spotGetDepth"
	MethodSpotGetAccounts   = "spotGetAccounts"
	MethodSpotGetBalance    = "spotGetBalance"
	MethodSpotPostOrder     = "spotPostOrder"
	MethodSpotCancelOrder   = "spotCancelOrder"
	MethodSpotCancelByCid   = "spotCancelByClientId"
	MethodSpotGetOrder      = "spotGetOrder"
	MethodSpotGetOrderByCid = "spotGetOrderByClientId"
	MethodSpotGetOpenOrders = "spotGetOpenOrders"
	MethodSpotGetOrders     = "spotGetOrders"
	MethodSpotGetHistory    = "spotGetHistoryOrders"
	MethodSpotGetMatches    = "spotGetMatchResults"

	MethodLinGetContracts    = "linGetContracts"
	MethodLinGetTickers      = "linGetTickers"
	MethodLinGetKline        = "linGetKline"
	MethodLinGetMarkKline    = "linGetMarkKline"
	MethodLinGetPremiumKline = "linGetPremiumKline"
	MethodInvGetMarkKline    = "invGetMarkKline"
	MethodInvGetPremiumKline = "invGetPremiumKline"
	MethodGetIndexKline      = "getIndexKline"
	MethodLinGetDepth        = "linGetDepth"
	MethodLinGetFunding      = "linGetFunding"
	MethodLinGetFundHist     = "linGetFundingHistory"
	MethodLinGetBalance      = "linGetBalance"
	MethodLinGetPositions    = "linGetPositions"
	MethodLinGetPosMode      = "linGetPositionMode"
	MethodLinPostLeverage    = "linPostLeverage"
	MethodLinPostOrder       = "linPostOrder"
	MethodLinCancelOrder     = "linCancelOrder"
	MethodLinGetOrder        = "linGetOrder"
	MethodLinGetOpens        = "linGetOpenOrders"
	MethodLinGetHistory      = "linGetHistoryOrders"
	MethodLinGetFills        = "linGetOrderDetails"

	// coin-margined swaps (inverse) use the legacy /swap-api/v1 family on the contract host
	MethodInvGetContracts = "invGetContracts"
	MethodInvGetTickers   = "invGetTickers"
	MethodInvGetKline     = "invGetKline"
	MethodInvGetDepth     = "invGetDepth"
	MethodInvGetFunding   = "invGetFunding"
	MethodInvPostOrder    = "invPostOrder"
	MethodInvCancelOrder  = "invCancelOrder"
	MethodInvGetOrder     = "invGetOrder"
	MethodInvGetOpens     = "invGetOpenOrders"

	MethodLinPostAlgo       = "linPostAlgoOrder"
	MethodLinCancelAlgo     = "linCancelAlgoOrders"
	MethodLinGetAlgo        = "linGetAlgoOrder"
	MethodLinGetAlgoOpens   = "linGetAlgoOpenOrders"
	MethodLinGetAlgoHistory = "linGetAlgoHistoryOrders"
)

// Spot order states.
const (
	spotStateCreated   = "created"
	spotStateSubmitted = "submitted"
	spotStatePartial   = "partial-filled"
	spotStatePartCanc  = "partial-canceled"
	spotStateFilled    = "filled"
	spotStateCanceled  = "canceled"
	spotStateCanceling = "canceling"
)

const (
	// paramBody replaces the JSON object body of a signed POST by the given value (a JSON array for algo cancels).
	paramBody    = "$body"
	acctTypeSpot = "spot"
	// ParamStates narrows spot FetchOrders (HTX `states`), default is all finished states.
	ParamStates = "states"
	// maxClientIdLen is the spot client-order-id limit; V5 contract ids must be numeric.
	maxClientIdLen = 64
)

var (
	// timeFrameMap maps banexg timeframes to HTX periods; spot and contracts share them except 1w/1M.
	// The plain day/week/month periods open at UTC+8 midnight, the utc ones at UTC midnight.
	timeFrameMap = map[string]string{
		"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "60min",
		"4h": "4hour", "1d": "1dayutc", "1w": "1weekutc", "1M": "1monutc",
	}
	// linTimeFrames are the periods accepted by contract kline endpoints (no 1week).
	linTimeFrames = map[string]string{
		"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "60min",
		"4h": "4hour", "1d": "1dayutc", "1M": "1monutc",
	}
)

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
