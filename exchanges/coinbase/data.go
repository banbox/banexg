package coinbase

import "github.com/banbox/banexg"

// Host keys. REST serves public (/market/*) and private endpoints from one base URL; the
// websocket market feed and the user feed live on different hosts.
const (
	HostRest   = "rest"
	HostWs     = "ws"
	HostWsUser = "ws_user"
)

const (
	MethodGetProducts = "getProducts"
	MethodGetProduct  = "getProduct"
	MethodGetTicker   = "getTicker"
	MethodGetCandles  = "getCandles"
	MethodGetBook     = "getBook"
	MethodGetAccounts = "getAccounts"
	MethodPostOrder   = "postOrder"
	MethodEditOrder   = "editOrder"
	MethodCancelOrder = "cancelOrders"
	MethodGetOrder    = "getOrder"
	MethodGetOrders   = "getOrders"
	MethodGetFills    = "getFills"
)

// Websocket channels as subscribed; Coinbase pushes level2 as channel "l2_data".
const (
	WsChanLevel2     = "level2"
	WsChanL2Data     = "l2_data"
	WsChanTrades     = "market_trades"
	WsChanCandles    = "candles"
	WsChanHeartbeats = "heartbeats"
	WsChanUser       = "user"
	wsSubscribe      = "subscribe"
	wsSnapshot       = "snapshot"
	wsOfferSide      = "offer"
)

// wsCandleTF is the only candle size of the websocket candles channel.
const wsCandleTF = "5m"

const (
	pageLimit    = 250 // accounts page size cap
	maxCandles   = 350
	spotProdType = "SPOT"
)

// Order configuration keys of the create order request.
const (
	cfgMarketIoc   = "market_market_ioc"
	cfgMarketFok   = "market_market_fok"
	cfgLimitGtc    = "limit_limit_gtc"
	cfgLimitGtd    = "limit_limit_gtd"
	cfgLimitFok    = "limit_limit_fok"
	cfgLimitIoc    = "sor_limit_ioc"
	cfgStopLimit   = "stop_limit_stop_limit_gtc"
	cfgStopLimGtd  = "stop_limit_stop_limit_gtd"
	stopDirUp      = "STOP_DIRECTION_STOP_UP"
	stopDirDown    = "STOP_DIRECTION_STOP_DOWN"
	tifGTD         = "GOOD_UNTIL_DATE_TIME"
	orderStatusOpn = "OPEN"
)

var (
	// timeFrameMap maps banexg timeframes to Coinbase candle granularities.
	timeFrameMap = map[string]string{
		"1m": "ONE_MINUTE", "5m": "FIVE_MINUTE", "15m": "FIFTEEN_MINUTE", "30m": "THIRTY_MINUTE",
		"1h": "ONE_HOUR", "2h": "TWO_HOUR", "4h": "FOUR_HOUR", "6h": "SIX_HOUR", "1d": "ONE_DAY",
	}

	tifNames = map[string]string{
		"GOOD_UNTIL_CANCELLED": banexg.TimeInForceGTC,
		"IMMEDIATE_OR_CANCEL":  banexg.TimeInForceIOC,
		"FILL_OR_KILL":         banexg.TimeInForceFOK,
		tifGTD:                 banexg.TimeInForceGTD,
	}
)

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
