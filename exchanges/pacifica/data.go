package pacifica

import "github.com/banbox/banexg"

// Host keys.
const (
	HostRest = "rest"
	HostWs   = "ws"
)

// Options and call parameters specific to Pacifica.
const (
	// OptApiConfigKey is the optional API Config Key (PF-API-KEY header) that raises the REST rate limit.
	OptApiConfigKey = "ApiConfigKey"
)

const (
	usdc          = "USDC"
	defWindow     = 5000 // default signature expiry window in ms (the exchange default is 30000)
	defSlippage   = "0.5"
	maxKlines     = 3900 // the documented cap is 4000 but requests above ~3960 are rejected (ccxt)
	pageLimit     = 100
	hourMS        = int64(3600 * 1000)
	wsPingPeriod  = 20 * 1000 // the server closes connections that stay silent for 60s
	maxPageRounds = 50
)

// instrument types of GET /info.
const (
	instSpot = "spot"
)

// Side values of the wire protocol.
const (
	sideBid = "bid"
	sideAsk = "ask"
)

// time in force values.
const (
	tifGTC = "GTC"
	tifIOC = "IOC"
	tifALO = "ALO"
	tifTOB = "TOB"
)

// IncomeFunding is the Income.IncomeType of funding payments.
const (
	IncomeFunding     = "FUNDING_FEE"
	IncomeRealizedPnl = "REALIZED_PNL"
	IncomeCommission  = "COMMISSION"
)

const (
	moreType    = "type"    // signature operation type of a signed endpoint
	moreAccount = "account" // the endpoint takes the account address as query parameter
	fldAccount  = "account" // wire field name of the account address
)

const (
	MethodGetInfo         = "getInfo"
	MethodGetPrices       = "getPrices"
	MethodGetKline        = "getKline"
	MethodGetMarkKline    = "getMarkKline"
	MethodGetBook         = "getBook"
	MethodGetFundingRates = "getFundingRateHistory"

	MethodGetAccount      = "getAccount"
	MethodGetSettings     = "getAccountSettings"
	MethodGetPositions    = "getPositions"
	MethodGetTrades       = "getTradeHistory"
	MethodGetFundingPaid  = "getFundingHistory"
	MethodGetOpenOrders   = "getOpenOrders"
	MethodGetOrderHistory = "getOrderHistory"
	MethodGetOrderById    = "getOrderHistoryById"

	MethodCreateOrder  = "createOrder"
	MethodCreateMarket = "createMarketOrder"
	MethodCreateStop   = "createStopOrder"
	MethodCancelOrder  = "cancelOrder"
	MethodCancelStop   = "cancelStopOrder"
	MethodEditOrder    = "editOrder"
	MethodSetLeverage  = "setLeverage"
	MethodSetMargin    = "setMarginMode"
)

// WebSocket subscription sources (also the channel names of the pushed frames).
const (
	WsBook      = "book"
	WsTrades    = "trades"
	WsCandle    = "candle"
	WsPrices    = "prices"
	WsAccInfo   = "account_info"
	WsAccPos    = "account_positions"
	WsAccOrders = "account_order_updates"
	WsAccTrades = "account_trades"
)

// timeFrameMap lists the supported candle intervals (identical on the wire).
var timeFrameMap = map[string]string{
	"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "2h": "2h", "4h": "4h",
	"8h": "8h", "12h": "12h", "1d": "1d", "1w": "1w", "1M": "1M",
}

var tifMap = map[string]string{
	"": tifGTC, banexg.TimeInForceGTC: tifGTC, banexg.TimeInForceIOC: tifIOC, // "": post only, see ParseOrderOpts
	"ALO": tifALO, tifTOB: tifTOB,
}

// triggerPrices maps ParamTriggerBy to trigger_price_type (last_trade_price is the default).
var triggerPrices = map[string]string{banexg.TriggerByLast: "last_trade_price", banexg.TriggerByMark: "mark_price", banexg.TriggerByMid: "mid_price"}
