package paradex

import (
	"time"

	"github.com/banbox/banexg"
)

// Host keys of Exchange.Hosts.
const (
	HostApi = "api" // REST, includes the /v1 prefix
	HostWs  = "ws"  // websocket
)

// Method names of Exchange.Apis.
const (
	MethodMarkets      = "markets"
	MethodSummary      = "summary"
	MethodKlines       = "klines"
	MethodBook         = "book"
	MethodFundingData  = "fundingData"
	MethodCreateOrder  = "createOrder"
	MethodModifyOrder  = "modifyOrder"
	MethodCancelOrder  = "cancelOrder"
	MethodCancelByCid  = "cancelByClientId"
	MethodGetOrder     = "getOrder"
	MethodGetByCid     = "getOrderByClientId"
	MethodOpenOrders   = "openOrders"
	MethodOrderHistory = "orderHistory"
	MethodFills        = "fills"
	MethodPositions    = "positions"
	MethodBalance      = "balance"
	MethodAccount      = "account"
)

// Websocket channels (the market symbol or ALL is appended after a dot).
const (
	ChanBook      = "order_book"
	ChanTrades    = "trades"
	ChanOrders    = "orders"
	ChanFills     = "fills"
	ChanPositions = "positions"
	wsAll         = "ALL"
	allMarkets    = "ALL"
)

const (
	authPath      = "auth/"
	jwtTTL        = 5 * time.Minute
	sigTTL        = 5 * time.Minute // validity of the signature that asks for a token
	jwtRefreshGap = time.Minute     // renew the token when it expires within this
	priceScale    = 8               // signed sizes and prices are integers with 8 decimals
	bookDepth     = 15              // depth of the order_book snapshot channel
	bookRate      = "100ms"
	maxKlineBars  = 1000
	defKlineLimit = 500
	defPageSize   = 100
	maxPageSize   = 1000
)

// timeFrameMap maps the standard timeframes to the kline resolution in minutes. The venue has no candles above one
// hour: 4h and 1d are built from hourly ones on UTC boundaries.
var timeFrameMap = map[string]string{"1m": "1", "3m": "3", "5m": "5", "15m": "15", "30m": "30", "1h": "60",
	"4h": "60", "1d": "60"}

// ParamRecvWindow limits (ms) how long after its signature time an order is still accepted.
const ParamRecvWindow = "recvWindow"

// spec documents the venue controls. Credentials: Secret = Stark private key, UID = account address (subkeys only).
var spec = banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
	{Key: banexg.ParamTimeInForce, Doc: "GTC, IOC, PO or RPI"},
	{Key: banexg.ParamSelfTradePrevention, Doc: "EXPIRE_MAKER, EXPIRE_TAKER or EXPIRE_BOTH"},
	{Key: banexg.ParamStopLossPrice, Doc: "reduce only stop loss order; amount 0 closes the position"},
	{Key: banexg.ParamTakeProfitPrice, Doc: "reduce only take profit order; amount 0 closes the position"},
	{Key: ParamRecvWindow, Doc: "ms after the signature time the order is still accepted"},
}}}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
