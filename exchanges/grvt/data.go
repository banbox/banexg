package grvt

// Host keys of Exchange.Hosts.
const (
	HostEdge     = "edge"     // auth
	HostTrades   = "trades"   // private REST
	HostMarket   = "market"   // public REST
	HostWsTrades = "wsTrades" // private ws
	HostWsMarket = "wsMarket" // public ws
)

// Method names of Exchange.Apis.
const (
	MethodInstruments  = "instruments"
	MethodTicker       = "ticker"
	MethodBook         = "book"
	MethodKline        = "kline"
	MethodFunding      = "funding"
	MethodTrades       = "trades"
	MethodCreateOrder  = "createOrder"
	MethodCancelOrder  = "cancelOrder"
	MethodGetOrder     = "getOrder"
	MethodOpenOrders   = "openOrders"
	MethodOrderHistory = "orderHistory"
	MethodFillHistory  = "fillHistory"
	MethodPositions    = "positions"
	MethodAccountSum   = "accountSummary"
)

// Websocket streams.
const (
	StreamBook     = "v1.book.s"
	StreamTrade    = "v1.trade"
	StreamCandle   = "v1.candle"
	StreamOrder    = "v1.order"
	StreamFill     = "v1.fill"
	StreamPosition = "v1.position"
)

const (
	chainIDMain = 325
	chainIDTest = 326

	priceMul     = 1_000_000_000 // limit price is signed with 9 decimals
	wsBookRateMs = 500
	defBookDepth = 50
	maxNs        = 1_000_000
)

var bookDepths = []int{10, 50, 100, 500}

// timeFrameMap maps the standard timeframes to GRVT candlestick intervals.
var timeFrameMap = map[string]string{
	"1m": "CI_1_M", "3m": "CI_3_M", "5m": "CI_5_M", "15m": "CI_15_M", "30m": "CI_30_M",
	"1h": "CI_1_H", "2h": "CI_2_H", "4h": "CI_4_H", "6h": "CI_6_H", "8h": "CI_8_H", "12h": "CI_12_H",
	"1d": "CI_1_D", "3d": "CI_3_D", "5d": "CI_5_D",
	"1w": "CI_1_W", "2w": "CI_2_W", "3w": "CI_3_W", "4w": "CI_4_W",
}
