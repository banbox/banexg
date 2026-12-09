package lighter

const (
	HostRest = "rest"
	HostWs   = "ws"
)

// REST methods (all under /api/v1/).
const (
	MethodOrderBookDetails = "orderBookDetails"
	MethodOrderBookOrders  = "orderBookOrders"
	MethodCandles          = "candles"
	MethodFundingRates     = "fundingRates"
	MethodFundings         = "fundings"
	MethodAccount          = "account"
	MethodAccountsByL1     = "accountsByL1Address"
	MethodActiveOrders     = "accountActiveOrders"
	MethodInactiveOrders   = "accountInactiveOrders"
	MethodTrades           = "trades"
	MethodNextNonce        = "nextNonce"
	MethodSendTx           = "sendTx"
)

// Options and call parameters specific to Lighter.
const (
	// OptApiKeyIndex is the API key slot (4..254), set on the account entry or on the options.
	OptApiKeyIndex = "ApiKeyIndex"

	ParamApiKeyIndex  = "apiKeyIndex"  // per-call override of the API key slot
	ParamAccountIndex = "accountIndex" // per-call override of the account index
)

const (
	chainMainnet = 304
	chainTestnet = 300

	defSlippage     = 0.05
	defOrderTTLMs   = 28 * 24 * 3600 * 1000 // matches the official signer's default order expiry
	txExpireMs      = 10*60*1000 - 1000     // official signer default: valid for 10 minutes minus a second margin
	candlePageSize  = 500
	bookOrderCap    = 250 // orderBookOrders accepts at most 250 orders per side
	usdc            = "USDC"
	imfTick         = 10000 // initial margin fraction is in 1/10000, leverage = 10000 / fraction
	authTTLSecs     = 3600
	fundingTickMs   = 3600 * 1000
	maxClientOrdIdx = 1<<48 - 1
)

var timeFrameMap = map[string]string{
	"1m": "1m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1h", "4h": "4h", "12h": "12h", "1d": "1d",
}
