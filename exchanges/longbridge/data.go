package longbridge

import "github.com/banbox/banexg"

// Host keys.
const (
	HostRest    = "rest"
	HostWsQuote = "ws_quote"
	HostWsTrade = "ws_trade"
	SiteCN      = "cn" // mainland China access points (.cn domains), select with Options["Site"]
)

// Option / credential keys beyond the banexg standard ones.
const (
// banexg.OptSymbols seeds LoadMarkets with these standard symbols (Longbridge has no list-all endpoint).
// banexg.OptRefreshToken is the OAuth refresh token (default account); per-account use the
// "RefreshToken" key inside the account's credential map.
// banexg.OptOnToken is a func(account string, tok banexg.Token) called after every token refresh,
// so the caller can persist the rotated tokens.
)

// Order params (create/edit order).
const (
	ParamOrderType       = "orderType"   // Longbridge order type: LO ELO MO AO ALO ODD SLO LIT MIT TSLPAMT TSLPPCT
	ParamLimitOffset     = "limitOffset" // TSLPAMT / TSLPPCT
	ParamMonitorPrice    = "monitorPrice"
	ParamTriggerCount    = "triggerCount"
	ParamLimitDepthLevel = "limitDepthLevel"
)

// Methods (keys of Apis).
const (
	MethodTokenRefresh = "tokenRefresh" // legacy access token refresh
	MethodOAuthToken   = "oauthToken"
	MethodSocketToken  = "socketToken"
	MethodTradeSubmit  = "tradeSubmit"
	MethodTradeReplace = "tradeReplace"
	MethodTradeCancel  = "tradeCancel"
	MethodTradeOrder   = "tradeOrder"
	MethodTradeToday   = "tradeToday"
	MethodTradeHistory = "tradeHistory"
	MethodExecToday    = "execToday"
	MethodExecHistory  = "execHistory"
	MethodAssetAccount = "assetAccount"
	MethodAssetStock   = "assetStock"
)

// Quote gateway commands (quote.Command in openapi-protobufs).
const (
	qcmdSubscribe   = 6
	qcmdUnsubscribe = 7
	qcmdTradePeriod = 8
	qcmdTradeDay    = 9
	qcmdStatic      = 10
	qcmdQuote       = 11
	qcmdDepth       = 14
	qcmdCandle      = 19
	qcmdHistCandle  = 27
	qcmdPushQuote   = 101
	qcmdPushDepth   = 102
	qcmdPushTrade   = 104
)

// Trade gateway commands (trade.Command).
const (
	tcmdSub    = 16
	tcmdUnsub  = 17
	tcmdNotify = 18
)

// Quote SubType.
const (
	subQuote = 1
	subDepth = 2
	subTrade = 4
)

// Candlestick request enums.
const (
	adjustNone    = 0
	adjustForward = 1
	queryByOffset = 1
	queryByDate   = 2
	dirBackward   = 0
	dirForward    = 1
)

// timeFrames maps banexg timeframes to Longbridge Period ids.
var timeFrames = map[string]string{
	"1m": "1", "2m": "2", "3m": "3", "5m": "5", "10m": "10", "15m": "15", "20m": "20", "30m": "30", "45m": "45",
	"1h": "60", "2h": "120", "3h": "180", "4h": "240", "1d": "1000", "1w": "2000", "1M": "3000", "3M": "3500", "1y": "4000",
}

// Order status mapping (https://open.longbridge.com/docs/trade/trade-definition#orderstatus).
var statusMap = map[string]string{
	"NotReported": banexg.OdStatusOpen, "ReplacedNotReported": banexg.OdStatusOpen,
	"ProtectedNotReported": banexg.OdStatusOpen, "VarietiesNotReported": banexg.OdStatusOpen,
	"DelayedNotReported": banexg.OdStatusOpen, "WaitToNew": banexg.OdStatusOpen,
	"NewStatus": banexg.OdStatusOpen, "WaitToReplace": banexg.OdStatusOpen,
	"PendingReplaceStatus": banexg.OdStatusOpen, "ReplacedStatus": banexg.OdStatusOpen,
	"PartialFilledStatus": banexg.OdStatusPartFilled, "FilledStatus": banexg.OdStatusFilled,
	"WaitToCancel": banexg.OdStatusCanceling, "PendingCancelStatus": banexg.OdStatusCanceling,
	"RejectedStatus": banexg.OdStatusRejected, "CanceledStatus": banexg.OdStatusCanceled,
	"ExpiredStatus": banexg.OdStatusExpired, "PartialWithdrawal": banexg.OdStatusCanceled,
}

// openStatuses are the raw statuses of live orders (for FetchOpenOrders).
var openStatuses = []string{"NotReported", "ReplacedNotReported", "ProtectedNotReported", "VarietiesNotReported",
	"DelayedNotReported", "WaitToNew", "NewStatus", "WaitToReplace", "PendingReplaceStatus", "ReplacedStatus",
	"PartialFilledStatus", "WaitToCancel", "PendingCancelStatus"}

// micOf maps Longbridge static-info exchange codes to ISO 10383 MIC; unknown codes fall back to the market.
var micOf = map[string]string{
	"SEHK": "XHKG", "HKEX": "XHKG", "NASD": "XNAS", "NYSE": "XNYS", "AMEX": "XASE", "ARCA": "ARCX",
	"BATS": "BATS", "OTC": "OTCM", "SSE": "XSHG", "SZSE": "XSHE", "SGX": "XSES",
}

// marketMIC maps a Longbridge market to the exchange whose zone and regular session it follows (US and CN are
// not one exchange: their ExgReal comes from the listing only).
var marketMIC = map[string]string{"HK": "XHKG", "US": "XNYS", "SH": "XSHG", "SZ": "XSHE", "CN": "XSHG", "SG": "XSES"}

// Price ticks. Longbridge static info carries no tick size, so the finest tick of each market is used
// (never rounding a valid price); the exchange rejects prices off the real tick table.
var marketTick = map[string]float64{"HK": 0.001, "US": 0.0001, "SH": 0.01, "SZ": 0.01, "SG": 0.001}
