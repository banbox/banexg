package edgex

// Host keys of Exchange.Hosts.
const (
	HostRest = "rest" // REST (all APIs except the asset API)
	HostWs   = "ws"   // websocket
)

// Method names of Exchange.Apis.
const (
	MethodMeta         = "meta"
	MethodTicker       = "ticker"
	MethodDepth        = "depth"
	MethodKline        = "kline"
	MethodFundingLast  = "fundingLatest"
	MethodFundingPage  = "fundingPage"
	MethodAccountAsset = "accountAsset"
	MethodCreateOrder  = "createOrder"
	MethodCancelByID   = "cancelById"
	MethodCancelByCid  = "cancelByClientId"
	MethodOrderByID    = "orderById"
	MethodOrderByCid   = "orderByClientId"
	MethodActiveOrders = "activeOrders"
	MethodHistOrders   = "historyOrders"
	MethodFills        = "fills"
)

// Option keys.
const (
	// OptSignerKey is the L2 signer private key (API Management -> Perps V2 -> SDK Signer). It is read from
	// the account entry of banexg.OptAccCreds, or from the top level options for a single account.
	OptSignerKey = "SignerKey"
)

// Websocket channels (public) and private events.
const (
	chanDepth = "depth"
	chanTrade = "trades"
	chanKline = "kline"

	privPath = "/api/v1/private/ws" // the signed request uri of the private websocket

	evSnapshot = "snapshot"
)

const (
	pricesLast      = "LAST_PRICE"
	signerTTLMs     = int64(30 * 24 * 3600 * 1000) // l2 signature window of an order
	l1OffsetMs      = int64(8 * 24 * 3600 * 1000)  // expireTime = l2ExpireTime - 8 days (the api requires l2 >= expire + 8d)
	maxOdBook       = 200
	maxFundingPages = 2000
)

// timeFrameMap maps the standard timeframes to edgeX kline types.
var timeFrameMap = map[string]string{
	"1m": "MINUTE_1", "5m": "MINUTE_5", "15m": "MINUTE_15", "30m": "MINUTE_30",
	"1h": "HOUR_1", "2h": "HOUR_2", "4h": "HOUR_4", "6h": "HOUR_6", "8h": "HOUR_8", "12h": "HOUR_12",
	"1d": "DAY_1", "1w": "WEEK_1", "1M": "MONTH_1",
}
