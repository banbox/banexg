package gate

import "github.com/banbox/banexg"

// Host keys. REST uses one base URL for spot and futures (futures paths carry the {settle} segment).
const (
	HostRest      = "rest"
	HostWsSpot    = "ws_spot"
	HostWsLinear  = "ws_linear"
	HostWsInverse = "ws_inverse"
)

// Gate futures settle currencies: linear (USDT-settled) and inverse (BTC-settled) contracts.
const (
	SettleUSDT = "usdt"
	SettleBTC  = "btc"
)

// Gate order fields and values.
const (
	TifGTC = "gtc"
	TifIOC = "ioc"
	TifPOC = "poc" // post only
	TifFOK = "fok"

	// PosModeDual is Account.position_mode when hedge mode is enabled.
	PosModeDual = "dual"

	// banexg.ParamAccountType is the banexg-level key for the spot order `account` field
	// (the plain key "account" is reserved by banexg.ParamAccount to select the credential set).
	SpotAcctUnified = "unified"
)

// unifiedKeyMode is /account/detail key.mode of unified accounts (1 is classic).
const unifiedKeyMode = 2

// Price trigger order id prefix, shared by futures and spot trigger orders.
const AlgoIdPrefix = "algo:"

const (
	MethodSpotGetPairs        = "spotGetPairs"
	MethodSpotGetTickers      = "spotGetTickers"
	MethodSpotGetBook         = "spotGetBook"
	MethodSpotGetCandles      = "spotGetCandles"
	MethodSpotGetAccounts     = "spotGetAccounts"
	MethodSpotGetOpenOrders   = "spotGetOpenOrders"
	MethodSpotGetOrders       = "spotGetOrders"
	MethodSpotGetMyTrades     = "spotGetMyTrades"
	MethodSpotPostOrder       = "spotPostOrder"
	MethodSpotGetOrder        = "spotGetOrder"
	MethodSpotDelOrder        = "spotDelOrder"
	MethodSpotPatchOrder      = "spotPatchOrder"
	MethodSpotPostPriceOrder  = "spotPostPriceOrder"
	MethodSpotGetPriceOrders  = "spotGetPriceOrders"
	MethodSpotGetPriceOrder   = "spotGetPriceOrder"
	MethodSpotDelPriceOrder   = "spotDelPriceOrder"
	MethodFutGetContracts     = "futGetContracts"
	MethodFutGetContract      = "futGetContract"
	MethodFutGetTickers       = "futGetTickers"
	MethodFutGetBook          = "futGetBook"
	MethodFutGetCandles       = "futGetCandles"
	MethodFutGetFunding       = "futGetFunding"
	MethodFutGetRiskTiers     = "futGetRiskTiers"
	MethodFutGetAccounts      = "futGetAccounts"
	MethodFutGetAccountBook   = "futGetAccountBook"
	MethodFutGetPositions     = "futGetPositions"
	MethodFutGetPosition      = "futGetPosition"
	MethodFutGetDualPosition  = "futGetDualPosition"
	MethodFutPostLeverage     = "futPostLeverage"
	MethodFutPostDualLeverage = "futPostDualLeverage"
	MethodFutPostCrossMode    = "futPostCrossMode"
	MethodFutPostDualCross    = "futPostDualCrossMode"
	MethodFutPostOrder        = "futPostOrder"
	MethodFutGetOrder         = "futGetOrder"
	MethodFutDelOrder         = "futDelOrder"
	MethodFutPutOrder         = "futPutOrder"
	MethodFutGetOrders        = "futGetOrders"
	MethodFutGetOrdersRange   = "futGetOrdersRange"
	MethodFutGetMyTrades      = "futGetMyTrades"
	MethodFutGetMyTradesRange = "futGetMyTradesRange"
	MethodFutPostPriceOrder   = "futPostPriceOrder"
	MethodFutGetPriceOrders   = "futGetPriceOrders"
	MethodFutGetPriceOrder    = "futGetPriceOrder"
	MethodFutDelPriceOrder    = "futDelPriceOrder"
	MethodAccountGetDetail    = "accountGetDetail"
	MethodUnifiedGetAccounts  = "unifiedGetAccounts"
)

// WebSocket channel suffixes; the prefix is "spot." or "futures.".
const (
	WsChanTickers      = "tickers"
	WsChanTrades       = "trades"
	WsChanCandles      = "candlesticks"
	WsChanOrderBook    = "order_book"
	WsChanOrders       = "orders"
	WsChanBalances     = "balances"
	WsChanPositions    = "positions"
	wsAll              = "!all"
	wsPingChan         = "ping"
	wsEventUpdate      = "update"
	wsEventAll         = "all"
	wsEventSubscribe   = "subscribe"
	wsEventUnsubscribe = "unsubscribe"
)

var (
	// timeFrameMap maps every supported timeframe to the venue interval.
	timeFrameMap = map[string]string{"1s": "1s", "10s": "10s", "1m": "1m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "2h": "2h", "4h": "4h", "6h": "6h", "8h": "8h", "12h": "12h", "1d": "1d", "7d": "7d", "1w": "7d", "30d": "30d", "1M": "30d"}

	// Gate order-book depth levels accepted by the snapshot channels.
	spotBookLevels = []int{5, 10, 20, 50, 100}
	futBookLevels  = []int{1, 5, 10, 20, 50, 100}

	tifMap = map[string]string{
		banexg.TimeInForceGTC: TifGTC,
		banexg.TimeInForceIOC: TifIOC,
		banexg.TimeInForceFOK: TifFOK,
		banexg.TimeInForcePO:  TifPOC,
		banexg.TimeInForceGTX: TifPOC,
	}
)

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
