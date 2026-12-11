package ctrader

import "github.com/banbox/banexg"

// HostWs is the host key of the Open API proxy (JSON over WebSocket, port 5036).
const HostWs = "ws"

// Adapter specific params of CreateOrder / EditOrder / FetchOHLCV (documented in readme.md).
const (
	ParamSlippageInPoints = "slippageInPoints"  // market: MARKET_RANGE slippage (price = base price); stop: slippage of STOP_LIMIT
	ParamStopTrigger      = "stopTriggerMethod" // TRADE | OPPOSITE | DOUBLE_TRADE | DOUBLE_OPPOSITE
)

// ProtoOATradingMode values of Symbol.TradingMode (1 and 2 are disabled; 2 still executes pending orders).
const (
	tmEnabled   = 0
	tmCloseOnly = 3
)

// Payload types (ProtoOAPayloadType) in use. A response is the request type + 1, except the live trendbar pair.
const (
	ptErrorCommon   = 50
	ptHeartbeat     = 51
	ptAppAuthReq    = 2100
	ptAccountAuth   = 2102
	ptVersionReq    = 2104
	ptNewOrderReq   = 2106
	ptCancelReq     = 2108
	ptAmendOrderReq = 2109
	ptAmendSLTPReq  = 2110
	ptCloseReq      = 2111
	ptAssetListReq  = 2112
	ptSymbolsReq    = 2114
	ptSymbolByIDReq = 2116
	ptTraderReq     = 2121
	ptTraderUpdate  = 2123
	ptReconcileReq  = 2124
	ptExecEvent     = 2126
	ptSubSpotsReq   = 2127
	ptUnsubSpotsReq = 2129
	ptSpotEvent     = 2131
	ptOrderErrEvent = 2132
	ptDealListReq   = 2133
	ptSubBarsReq    = 2135
	ptUnsubBarsReq  = 2136
	ptTrendbarsReq  = 2137
	ptMarginChanged = 2141
	ptErrorRes      = 2142
	ptTokenInvalid  = 2147
	ptClientDisc    = 2148
	ptAccountsReq   = 2149
	ptClassListReq  = 2153
	ptDepthEvent    = 2155
	ptSubDepthReq   = 2156
	ptUnsubDepthReq = 2158
	ptCategoryReq   = 2160
	ptAccountDisc   = 2164
	ptRefreshReq    = 2173
	ptOrderListReq  = 2175
	ptOrderDetails  = 2181
	ptPnLReq        = 2187
)

// resOf maps a request type to its response type.
func resOf(req int) int {
	if req == ptSubBarsReq || req == ptUnsubBarsReq {
		return req + 30 // 2165, 2166
	}
	return req + 1
}

// histTypes are limited to 5 requests per second per connection, every other request to 50.
var histTypes = map[int]bool{ptTrendbarsReq: true, ptDealListReq: true, ptOrderListReq: true, 2143: true, 2145: true,
	2179: true, 2183: true, 2185: true}

// eventTypes are pushed by the server and handled by sess.handle.
var eventTypes = map[int]bool{ptTraderUpdate: true, ptExecEvent: true, ptSpotEvent: true, ptMarginChanged: true,
	ptTokenInvalid: true, ptClientDisc: true, ptDepthEvent: true, ptAccountDisc: true, ptOrderErrEvent: true}

// Enum values (ProtoOA* enums).
const (
	sideBuy  = 1
	sideSell = 2

	otMarket      = 1
	otLimit       = 2
	otStop        = 3
	otProtect     = 4 // STOP_LOSS_TAKE_PROFIT
	otMarketRange = 5
	otStopLimit   = 6

	tifGTD = 1
	tifGTC = 2
	tifIOC = 3
	tifFOK = 4
	tifMOO = 5

	osAccepted  = 1
	osFilled    = 2
	osRejected  = 3
	osExpired   = 4
	osCancelled = 5

	exOrderAccepted   = 2
	exOrderFilled     = 3
	exOrderReplaced   = 4
	exOrderCancelled  = 5
	exOrderExpired    = 6
	exOrderRejected   = 7
	exCancelRejected  = 8
	exSwap            = 9
	exDepositWithdraw = 10
	exPartialFill     = 11

	accHedged = 0
	accNetted = 1

	swapPips    = 0
	swapPercent = 1
	swapPoints  = 2
)

// priceScale: prices in spot events, depth and trendbars are integers in 1/100000 of a price unit.
const priceScale = 100000.0

// ProtoOACommissionType and the quote-currency value of ProtoOAMinCommissionType.
const (
	ctUSDPerMillion  = 1 // USD per million USD of traded volume
	ctUSDPerLot      = 2 // USD per lot
	ctPercentOfValue = 3 // percent of the traded value
	ctQuotePerLot    = 4 // quote currency per lot
	minCommQuote     = 2
)

// volScale: volumes are integers in 0.01 of a base unit ("cents").
const volScale = 100.0

var (
	// periods maps timeframes to ProtoOATrendbarPeriod.
	periods = map[string]int{"1m": 1, "2m": 2, "3m": 3, "4m": 4, "5m": 5, "10m": 6, "15m": 7, "30m": 8,
		"1h": 9, "4h": 10, "12h": 11, "1d": 12, "1w": 13, "1M": 14}
	periodNames = map[string]string{"1m": "M1", "2m": "M2", "3m": "M3", "4m": "M4", "5m": "M5", "10m": "M10",
		"15m": "M15", "30m": "M30", "1h": "H1", "4h": "H4", "12h": "H12", "1d": "D1", "1w": "W1", "1M": "MN1"}

	// odTypeOut maps ProtoOAOrderType to banexg order types. STOP_LIMIT is "stop" (stop with a limit), STOP is "stop_market".
	odTypeOut = map[int]string{otMarket: banexg.OdTypeMarket, otMarketRange: banexg.OdTypeMarket, otLimit: banexg.OdTypeLimit,
		otStop: banexg.OdTypeStopMarket, otStopLimit: banexg.OdTypeStopLimit}
	tifOut = map[int]string{tifGTD: banexg.TimeInForceGTD, tifGTC: banexg.TimeInForceGTC, tifIOC: banexg.TimeInForceIOC,
		tifFOK: banexg.TimeInForceFOK, tifMOO: "MOO"}
	tifIn = map[string]int{banexg.TimeInForceGTD: tifGTD, banexg.TimeInForceGTC: tifGTC, banexg.TimeInForceIOC: tifIOC,
		banexg.TimeInForceFOK: tifFOK, "MOO": tifMOO}
	triggerIn = map[string]int{"TRADE": 1, "OPPOSITE": 2, "DOUBLE_TRADE": 3, "DOUBLE_OPPOSITE": 4}

	// enumNames lets Enum fields decode when the proxy sends enum names instead of numbers.
	enumNames = map[string]int{
		"BUY": 1, "SELL": 2,
		"MARKET": 1, "LIMIT": 2, "STOP": 3, "STOP_LOSS_TAKE_PROFIT": 4, "MARKET_RANGE": 5, "STOP_LIMIT": 6,
		"GOOD_TILL_DATE": 1, "GOOD_TILL_CANCEL": 2, "IMMEDIATE_OR_CANCEL": 3, "FILL_OR_KILL": 4, "MARKET_ON_OPEN": 5,
		"ORDER_STATUS_ACCEPTED": 1, "ORDER_STATUS_FILLED": 2, "ORDER_STATUS_REJECTED": 3, "ORDER_STATUS_EXPIRED": 4,
		"ORDER_STATUS_CANCELLED": 5,
		"ORDER_ACCEPTED":         2, "ORDER_FILLED": 3, "ORDER_REPLACED": 4, "ORDER_CANCELLED": 5, "ORDER_EXPIRED": 6,
		"ORDER_REJECTED": 7, "ORDER_CANCEL_REJECTED": 8, "SWAP": 9, "DEPOSIT_WITHDRAW": 10, "ORDER_PARTIAL_FILL": 11,
		"POSITION_STATUS_OPEN": 1, "POSITION_STATUS_CLOSED": 2, "POSITION_STATUS_CREATED": 3, "POSITION_STATUS_ERROR": 4,
		"HEDGED": 0, "NETTED": 1, "SPREAD_BETTING": 2,
		"PIPS": 0, "PERCENTAGE": 1, "POINTS": 2,
		"USD_PER_MILLION_USD": ctUSDPerMillion, "USD_PER_LOT": ctUSDPerLot, "PERCENTAGE_OF_VALUE": ctPercentOfValue,
		"QUOTE_CCY_PER_LOT": ctQuotePerLot, "CURRENCY": 1, "QUOTE_CURRENCY": minCommQuote,
		"ENABLED": 0, "DISABLED_WITHOUT_PENDINGS_EXECUTION": 1, "DISABLED_WITH_PENDINGS_EXECUTION": 2, "CLOSE_ONLY_MODE": 3,
		"FILLED": 2, "PARTIALLY_FILLED": 3, "REJECTED": 4,
		"M1": 1, "M2": 2, "M3": 3, "M4": 4, "M5": 5, "M10": 6, "M15": 7, "M30": 8, "H1": 9, "H4": 10, "H12": 11,
		"D1": 12, "W1": 13, "MN1": 14,
		"NONE": 0, "MONDAY": 1, "TUESDAY": 2, "WEDNESDAY": 3, "THURSDAY": 4, "FRIDAY": 5, "SATURDAY": 6, "SUNDAY": 7,
	}
)
