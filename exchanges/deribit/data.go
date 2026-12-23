package deribit

import "github.com/banbox/banexg"

// Host keys. REST and websocket share one JSON-RPC namespace (/api/v2 over HTTP, /ws/api/v2 over websocket).
const (
	HostRest = "rest"
	HostWs   = "ws"
)

// Instrument kinds and order fields as named by Deribit.
const (
	KindSpot   = "spot"
	KindFuture = "future"
	KindOption = "option"

	typeReversed = "reversed" // instrument_type of coin-margined (inverse) instruments
	periodPerp   = "perpetual"

	tifGTC = "good_til_cancelled"
	tifGTD = "good_til_day"
	tifFOK = "fill_or_kill"
	tifIOC = "immediate_or_cancel"

	// triggerLast is the default trigger source of stop orders (see triggerSources).
	triggerLast = "last_price"
)

const (
	MethodGetInstruments    = "getInstruments"
	MethodGetTicker         = "getTicker"
	MethodGetBookSummary    = "getBookSummary"
	MethodGetOrderBook      = "getOrderBook"
	MethodGetChart          = "getChart"
	MethodGetFundingHistory = "getFundingHistory"
	MethodGetSummaries      = "getSummaries"
	MethodGetPositions      = "getPositions"
	MethodBuy               = "buy"
	MethodSell              = "sell"
	MethodCancel            = "cancel"
	MethodEdit              = "edit"
	MethodGetOrderState     = "getOrderState"
	MethodGetOrderTrades    = "getOrderTrades"
	MethodGetOpenOrders     = "getOpenOrders"
	MethodGetOpenOrdersBy   = "getOpenOrdersByInstrument"
	MethodGetOrderHistory   = "getOrderHistory"
	MethodGetUserTrades     = "getUserTrades"
)

// WebSocket channel prefixes and JSON-RPC methods.
const (
	WsChanBook      = "book"
	WsChanTrades    = "trades"
	WsChanChart     = "chart.trades"
	WsChanTicker    = "ticker"
	WsChanUserTrade = "user.trades"
	WsChanPortfolio = "user.portfolio"

	wsIntv        = "100ms" // public streams; "raw" needs an authenticated connection
	wsMethodSub   = "public/subscribe"
	wsMethodUnsub = "public/unsubscribe"
	wsMethodAuth  = "public/auth"
	wsMethodBeat  = "public/set_heartbeat"
	wsMethodTest  = "public/test"
	wsBeatSecs    = 30
	wsReauthSecs  = 600
)

var (
	// timeFrameMap maps banexg timeframes to Deribit chart resolutions (minutes, or "1D").
	timeFrameMap = map[string]string{
		"1m": "1", "3m": "3", "5m": "5", "10m": "10", "15m": "15", "30m": "30",
		"1h": "60", "2h": "120", "3h": "180", "6h": "360", "12h": "720", "1d": "1D",
	}

	// bookDepths are the depths accepted by public/get_order_book.
	bookDepths = []int{1, 5, 10, 20, 50, 100, 1000, 10000}

	tifMap = map[string]string{
		banexg.TimeInForceGTC: tifGTC,
		banexg.TimeInForceIOC: tifIOC,
		banexg.TimeInForceFOK: tifFOK,
		banexg.TimeInForceGTD: tifGTD,
	}
	tifBack = map[string]string{
		tifGTC: banexg.TimeInForceGTC, tifGTD: banexg.TimeInForceGTD,
		tifFOK: banexg.TimeInForceFOK, tifIOC: banexg.TimeInForceIOC,
	}
)

// triggerSources maps ParamTriggerBy to Deribit trigger.
var triggerSources = map[string]string{banexg.TriggerByLast: triggerLast, banexg.TriggerByMark: "mark_price", banexg.TriggerByIndex: "index_price"}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
