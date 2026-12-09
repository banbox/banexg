package tradovate

import "github.com/banbox/banexg"

// Host keys: the REST API, the trading/user WebSocket and the market data WebSocket.
const (
	HostRest = "rest"
	HostWs   = "ws"
	HostMd   = "md"
)

// Options / credential-map keys of this adapter. The credential fields map as follows: ApiKey = user name,
// Password = password, Secret = API key secret (sec), UID = trading account name or id when the user owns several.
const (
	OptAppID      = "AppId"      // registered application name sent as appId (default "banexg")
	OptAppVersion = "AppVersion" // sent as appVersion (default "1.0")
	OptDeviceID   = "DeviceId"   // stable device id sent as deviceId (default derived from the user name)
	OptCid        = "Cid"        // API key client id (cid), goes with Secret
)

// Adapter specific params of CreateOrder / EditOrder / FetchOHLCV (documented in readme.md).
const (
	ParamIsAutomated = "isAutomated" // bool, default true: the order is placed by software (CME rule 536-B)
	ParamOperatorID  = "customTag50" // operator id, only when NinjaTrader configured an allow-list for the user
)

const (
	MethodAuth          = "accessTokenRequest"
	MethodRenew         = "renewAccessToken"
	MethodAccountList   = "accountList"
	MethodProductList   = "productList"
	MethodExchangeList  = "exchangeList"
	MethodCurrencyList  = "currencyList"
	MethodMaturityLDeps = "contractMaturityLDeps"
	MethodContractLDeps = "contractLDeps"
	MethodPlaceOrder    = "placeOrder"
	MethodCancelOrder   = "cancelOrder"
	MethodModifyOrder   = "modifyOrder"
	MethodOrderItem     = "orderItem"
	MethodOrderLDeps    = "orderLDeps"
	MethodVersionLDeps  = "orderVersionLDeps"
	MethodFillLDeps     = "fillLDeps"
	MethodPositionLDeps = "positionLDeps"
	MethodCashSnapshot  = "cashBalanceSnapshot"
	MethodCashLDeps     = "cashBalanceLDeps"
)

// paramToken carries the access token from the caller into Sign (never sent as a parameter).
const paramToken = "_token"

// timeFrames maps timeframes to the chart elementSize (minutes; 1d is a DailyBar of size 1).
var timeFrames = map[string]string{"1m": "1", "3m": "3", "5m": "5", "15m": "15", "30m": "30", "1h": "60", "2h": "120",
	"4h": "240", "1d": "1"}

// Order types of the order request, and order status / action names of the entities.
const (
	tvMarket    = "Market"
	tvLimit     = "Limit"
	tvStop      = "Stop"
	tvStopLimit = "StopLimit"
	tvMIT       = "MIT"
)

// Stream event names and entity types.
const (
	evProps    = "props"
	evMd       = "md"
	evChart    = "chart"
	evShutdown = "shutdown"
)

// Realtime endpoints.
const (
	epAuthorize = "authorize"
	epSync      = "user/syncrequest"
	epQuoteSub  = "md/subscribeQuote"
	epQuoteUn   = "md/unsubscribeQuote"
	epDomSub    = "md/subscribeDOM"
	epDomUn     = "md/unsubscribeDOM"
	epChart     = "md/getChart"
	epChartUn   = "md/cancelChart"
)

// syncEntities are the entity types the user stream is asked for.
var syncEntities = []string{"order", "fill", "position", "cashBalance"}

// statusOut maps ordStatus to banexg order status.
var statusOut = map[string]string{
	"PendingNew": banexg.OdStatusOpen, "Working": banexg.OdStatusOpen, "Suspended": banexg.OdStatusOpen,
	"PendingReplace": banexg.OdStatusOpen, "Unknown": banexg.OdStatusOpen,
	"PendingCancel": banexg.OdStatusCanceling, "Canceled": banexg.OdStatusCanceled,
	"Filled": banexg.OdStatusFilled, "Completed": banexg.OdStatusFilled,
	"Expired": banexg.OdStatusExpired, "Rejected": banexg.OdStatusRejected,
}

// typeOut maps order types to banexg order types.
var typeOut = map[string]string{
	tvMarket: banexg.OdTypeMarket, "MarketLimit": banexg.OdTypeMarket, "MarketWithProtection": banexg.OdTypeMarket,
	tvLimit: banexg.OdTypeLimit, tvStop: banexg.OdTypeStopMarket, tvStopLimit: banexg.OdTypeStopLimit,
	tvMIT: "market_if_touched", "LimitIfTouched": "limit_if_touched", "TrailingStop": banexg.OdTypeTrailingStopMarket,
}

// tifIn maps banexg time in force to the API names.
var tifIn = map[string]string{banexg.TimeInForceGTC: "GTC", banexg.TimeInForceIOC: "IOC", banexg.TimeInForceFOK: "FOK",
	banexg.TimeInForceGTD: "GTD", "DAY": "Day"}

// tifOut is the reverse of tifIn.
var tifOut = map[string]string{"GTC": banexg.TimeInForceGTC, "IOC": banexg.TimeInForceIOC, "FOK": banexg.TimeInForceFOK,
	"GTD": banexg.TimeInForceGTD, "Day": "DAY"}
