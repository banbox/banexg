package extended

import (
	"time"

	"github.com/banbox/banexg"
)

// Host keys of Exchange.Hosts.
const (
	HostApi = "api" // REST, e.g. https://api.starknet.extended.exchange
	HostWs  = "ws"  // websocket, one connection per stream path
)

// Method names of Exchange.Apis.
const (
	MethodMarkets    = "markets"
	MethodStarknet   = "starknet"
	MethodBook       = "book"
	MethodCandles    = "candles"
	MethodFunding    = "funding"
	MethodAccount    = "accountInfo"
	MethodBalance    = "balance"
	MethodPositions  = "positions"
	MethodOpenOrders = "openOrders"
	MethodOrderHist  = "orderHistory"
	MethodOrderByID  = "orderById"
	MethodOrderByExt = "orderByExternalId"
	MethodMyTrades   = "myTrades"
	MethodCreate     = "createOrder"
	MethodCreateRfq  = "createRfqOrder"
	MethodCancelByID = "cancelById"
	MethodCancelExt  = "cancelByExternalId"
)

// Stream path of each websocket channel (appended to the ws host).
const (
	ChanBook      = "orderbooks"
	ChanTrades    = "publicTrades"
	ChanMarkPrice = "prices/mark"
	ChanAccount   = "account"
)

const (
	wsPrefix        = "/stream.extended.exchange/v1/"
	apiPrefix       = "api/v1/"
	userAgent       = "banexg-extended"
	defExpiry       = 27 * 24 * time.Hour // GTT orders live at most 28 days on testnet and 90 days on mainnet
	settleBuffer    = 14 * 24 * 3600      // seconds added to the signed settlement expiry
	defFee          = "0.0005"            // highest accepted fee rate of an order (base tier crypto perp taker fee is 0.00035; the official SDK defaults to 0.00055)
	defSlippage     = 0.0075              // price bound of market orders, as in the official SDK
	maxCandleLimit  = 2800
	defKlineLimit   = 500
	maxNonce        = 1 << 31
	defPageLimit    = 100
	maxPageLimit    = 1000
	collateralAsset = "USD"
)

// timeFrameMap maps the standard timeframes to the ISO 8601 durations of the API.
var timeFrameMap = map[string]string{
	"1m": "PT1M", "5m": "PT5M", "15m": "PT15M", "30m": "PT30M", "1h": "PT1H", "2h": "PT2H", "4h": "PT4H",
	"8h": "PT8H", "12h": "PT12H", "1d": "PT24H", "1w": "P7D", "1M": "P30D",
}

// ParamFee is the highest accepted fee rate of an order as a decimal string ("0.0005"). It must not be below the
// taker fee.
const ParamFee = "fee"

// defSTP is the default self trade protection level.
const defSTP = "ACCOUNT"

// triggerPrices maps banexg.ParamTriggerBy to the trigger price type of conditional orders.
var triggerPrices = map[string]string{banexg.TriggerByLast: "LAST", banexg.TriggerByMark: "MARK", banexg.TriggerByIndex: "INDEX"}

// spec documents the venue controls. Credentials: ApiKey = API key, Secret = Stark private key, UID = vault id.
var spec = banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
	{Key: ParamFee, Doc: "highest accepted fee rate, default 0.0005"},
	{Key: banexg.ParamSlippage, Doc: "price bound of market orders around the best price, default 0.0075"},
	{Key: banexg.ParamGoodTillDate, Doc: "order expiry, default 27 days ahead"},
	{Key: banexg.ParamSelfTradePrevention, Doc: "DISABLED, ACCOUNT (default) or CLIENT"},
	{Key: banexg.ParamTriggerBy, Doc: "last (default), mark or index"},
	{Key: banexg.ParamTriggerDirection, Doc: "overrides the direction derived from the trigger kind"},
}}}
