package cryptocom

import "github.com/banbox/banexg"

// Host keys. Public and private REST share one base URL; market data and the user API are two websocket endpoints.
const (
	HostRest     = "rest"
	HostWsMarket = "wsMarket"
	HostWsUser   = "wsUser"
)

// Instrument types of public/get-instruments.
const (
	instSpot   = "CCY_PAIR"
	instPerp   = "PERPETUAL_SWAP"
	instFuture = "FUTURE"

	productCrypto = "DIGITAL_CURRENCIES" // other product types (EQUITY, COMMODITIES ...) are synthetic perpetuals
)

const (
	MethodGetInstruments  = "getInstruments"
	MethodGetTickers      = "getTickers"
	MethodGetBook         = "getBook"
	MethodGetCandles      = "getCandles"
	MethodGetValuations   = "getValuations"
	MethodUserBalance     = "userBalance"
	MethodGetPositions    = "getPositions"
	MethodCreateOrder     = "createOrder"
	MethodCancelOrder     = "cancelOrder"
	MethodAmendOrder      = "amendOrder"
	MethodGetOrderDetail  = "getOrderDetail"
	MethodGetOpenOrders   = "getOpenOrders"
	MethodGetOrderHistory = "getOrderHistory"
	MethodGetTrades       = "getTrades"
	MethodAdvCreateOrder  = "advCreateOrder"
	MethodAdvCancelOrder  = "advCancelOrder"
	MethodAdvOrderDetail  = "advOrderDetail"
	MethodAdvOpenOrders   = "advOpenOrders"
)

// Websocket channels and commands.
const (
	wsChanBook     = "book"
	wsChanTrade    = "trade"
	wsChanCandle   = "candlestick"
	wsChanMark     = "mark"
	wsChanMyTrade  = "user.trade"
	wsChanBalance  = "user.balance"
	wsMethodSub    = "subscribe"
	wsMethodUnsub  = "unsubscribe"
	wsMethodAuth   = "public/auth"
	wsMethodBeat   = "public/heartbeat"
	wsMethodBeatOk = "public/respond-heartbeat"
	wsSubBatch     = 50 // channels per subscribe request
	wsBookFreqMs   = 100
)

const (
	maxCandles = 300 // rows per public/get-candlestick call
	// maxEmptyWindows stops forward candle paging after this many windows without a row
	maxEmptyWindows = 100
	maxHistory      = 100 // rows per private history call
	maxClientOid    = 36
	maxBookDepth    = 50
)

// Order types, time in force and execution instructions as named by Crypto.com.
const (
	odLimit      = "LIMIT"
	odMarket     = "MARKET"
	odStopLoss   = "STOP_LOSS"
	odStopLimit  = "STOP_LIMIT"
	odTakeProfit = "TAKE_PROFIT"
	odTakeLimit  = "TAKE_PROFIT_LIMIT"
	execPostOnly = "POST_ONLY"
	execReduce   = "REDUCE_ONLY"
)

var (
	// timeFrameMap maps banexg timeframes to Crypto.com periods. 6h is accepted by the live API although the
	// documentation does not list it; 3m, 1w and 3h are rejected (1w is 7D, 2w is 14D).
	timeFrameMap = map[string]string{
		"1m": "1m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "2h": "2h", "4h": "4h", "6h": "6h",
		"12h": "12h", "1d": "1D", "1w": "7D", "2w": "14D", "1M": "1M",
	}

	tifMap = map[string]string{
		banexg.TimeInForceGTC: "GOOD_TILL_CANCEL",
		banexg.TimeInForceIOC: "IMMEDIATE_OR_CANCEL",
		banexg.TimeInForceFOK: "FILL_OR_KILL",
	}
	tifBack = map[string]string{
		"GOOD_TILL_CANCEL": banexg.TimeInForceGTC, "IMMEDIATE_OR_CANCEL": banexg.TimeInForceIOC,
		"FILL_OR_KILL": banexg.TimeInForceFOK,
	}

	orderTypeBack = map[string]string{
		odLimit: banexg.OdTypeLimit, odMarket: banexg.OdTypeMarket, odStopLoss: banexg.OdTypeStopMarket,
		odStopLimit: banexg.OdTypeStopLimit, odTakeProfit: banexg.OdTypeTakeProfitMarket, odTakeLimit: banexg.OdTypeTakeProfitLimit,
	}
)
