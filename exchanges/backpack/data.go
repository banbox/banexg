package backpack

import "github.com/banbox/banexg"

// Host keys.
const (
	HostRest = "rest"
	HostWs   = "ws"
)

// Market types and symbol suffix of Backpack ids: SOL_USDC (spot) and SOL_USDC_PERP (USDC-margined perpetual).
const (
	TypeSpot   = "SPOT"
	TypePerp   = "PERP"
	perpSuffix = "_PERP"
)

// Order fields and values.
const (
	SideBid = "Bid"
	SideAsk = "Ask"

	TypeMarket = "Market"
	TypeLimit  = "Limit"

	TifGTC = "GTC"
	TifIOC = "IOC"
	TifFOK = "FOK"

	// OrderBookState values of an active market.
	stateOpen = "Open"

	// IncomeFunding is the Income.IncomeType of funding payments.
	IncomeFunding = "FUNDING_FEE"
)

// Window is the default X-Window (ms) of signed requests.
const defWindow = 5000

// instruction keys of the signing string, declared in Entry.More["instruction"].
const (
	moreInstruction = "instruction"
	instrSubscribe  = "subscribe"
)

const (
	MethodGetMarkets       = "getMarkets"
	MethodGetTickers       = "getTickers"
	MethodGetTicker        = "getTicker"
	MethodGetDepth         = "getDepth"
	MethodGetMarkPrices    = "getMarkPrices"
	MethodGetKlines        = "getKlines"
	MethodGetFundingRates  = "getFundingRates"
	MethodGetBorrowMarkets = "getBorrowLendMarkets"

	MethodGetCapital        = "getCapital"
	MethodGetCollateral     = "getCollateral"
	MethodGetAccount        = "getAccount"
	MethodGetBorrowPosition = "getBorrowLendPositions"
	MethodGetPositions      = "getPositions"
	MethodGetOrder          = "getOrder"
	MethodPostOrder         = "postOrder"
	MethodDelOrder          = "delOrder"
	MethodGetOpenOrders     = "getOpenOrders"
	MethodDelOrders         = "delOrders"
	MethodGetOrderHistory   = "getOrderHistory"
	MethodGetFills          = "getFills"
	MethodGetFundingHistory = "getFundingHistory"
)

// WebSocket stream names; the symbol (or interval and symbol for klines) is appended after a dot.
const (
	WsDepth     = "depth"
	WsTrade     = "trade"
	WsKline     = "kline"
	WsMarkPrice = "markPrice"
	WsOrder     = "account.orderUpdate"
	WsBalance   = "account.balanceUpdate"
	WsPosition  = "account.positionUpdate"
)

var (
	// timeFrameMap maps every supported timeframe to the venue interval.
	timeFrameMap = map[string]string{"1s": "1s", "1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "2h": "2h", "4h": "4h", "6h": "6h", "8h": "8h", "12h": "12h", "1d": "1d", "3d": "3d", "1w": "1w", "1M": "1month"}

	// depthLevels are the `limit` values accepted by GET /depth.
	depthLevels = []int{5, 10, 20, 50, 100, 500, 1000}
)

// maxKlines is the largest number of candles one GET /klines window may span.
const maxKlines = 2000

var tifs = map[string]string{banexg.TimeInForceGTC: TifGTC, banexg.TimeInForceIOC: TifIOC, banexg.TimeInForceFOK: TifFOK}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
