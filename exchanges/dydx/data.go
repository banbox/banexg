package dydx

import (
	"time"

	"github.com/banbox/banexg"
)

// Host keys of Exchange.Hosts.
const (
	HostIndexer = "indexer" // Indexer REST, includes the /v4 prefix
	HostWs      = "ws"      // Indexer websocket
	HostNode    = "node"    // validator node REST (Cosmos SDK gateway), used to read accounts and broadcast
)

// Method names of Exchange.Apis.
const (
	MethodMarkets    = "markets"
	MethodBook       = "book"
	MethodCandles    = "candles"
	MethodFunding    = "funding"
	MethodTrades     = "trades"
	MethodSubaccount = "subaccount"
	MethodPositions  = "positions"
	MethodOrders     = "orders"
	MethodOrder      = "order"
	MethodFills      = "fills"
	MethodAccount    = "accountInfo"
	MethodLatest     = "latestBlock"
	MethodBroadcast  = "broadcast"
)

// Websocket channels of the Indexer.
const (
	ChanBook       = "v4_orderbook"
	ChanTrades     = "v4_trades"
	ChanCandles    = "v4_candles"
	ChanSubaccount = "v4_subaccounts"
)

// Options and call parameters specific to dYdX.
const (
	// OptChainId overrides the Cosmos chain id (default by environment).
	OptChainId = "ChainId"
	// ParamSubaccount selects the subaccount number of a call instead of the credential UID (default 0).
	// Isolated margin positions live in subaccounts 128 and above.
	ParamSubaccount = "subaccount"
	// ParamGoodTilBlock overrides the block height up to which a short-term order or cancel is valid.
	ParamGoodTilBlock = "goodTilBlock"
	// ParamOrderFlags tells CancelOrder which kind of order is cancelled (0 short-term, 64 long-term) when it is not known
	// from this session or the Indexer.
	ParamOrderFlags = "orderFlags"
	// ParamShortTerm makes a limit order short-term (valid for a few blocks, not stored by the chain); the default for
	// market orders and IOC/FOK limits. Long-term is the default for the other limit orders.
	ParamShortTerm = "shortTerm"
)

var spec = banexg.VenueSpec{
	Options: []banexg.ParamDoc{{Key: OptChainId, Doc: "Cosmos chain id override"}},
	Params: map[string][]banexg.ParamDoc{
		banexg.ApiCreateOrder: {
			{Key: banexg.ParamClientOrderId, Doc: "uint32 as text, random when absent"},
			{Key: banexg.ParamSlippage, Doc: "price band of market orders around the oracle price, default 0.05"},
			{Key: banexg.ParamGoodTillDate, Doc: "expiry of a long-term order, default 30 days, at most 95 days ahead"},
			{Key: ParamShortTerm, Doc: "limit order valid for a few blocks only"},
			{Key: ParamGoodTilBlock, Doc: "last block of a short-term order"},
			{Key: ParamSubaccount, Doc: "subaccount number"},
		},
		banexg.ApiCancelOrder: {
			{Key: ParamOrderFlags, Doc: "0 short-term, 64 long-term (default) when cancelling by client id"},
			{Key: ParamGoodTilBlock, Doc: "last block of the cancel of a short-term order"},
			{Key: banexg.ParamGoodTillDate, Doc: "expiry of the cancel of a long-term order"},
			{Key: ParamSubaccount, Doc: "subaccount number"},
		},
	},
}

const (
	chainMainnet     = "dydx-mainnet-1"
	chainTestnet     = "dydx-testnet-4"
	shortBlockFwd    = 15                                     // short-term orders live this many blocks (the window is 20), as the JS client
	defGoodTilSecs   = 30 * 24 * 3600                         // long-term orders
	maxGoodTilSecs   = 95 * 24 * 3600                         // chain limit of StatefulOrderTimeSliceDuration * ...
	defSlippage      = 0.05                                   // market order band
	candleCap        = 1000                                   // candles per request
	fillCap          = 100                                    // rows per fills request
	orderCap         = 500                                    // rows per orders request
	fundingCap       = 100                                    // rows per historicalFunding request
	wsPingPeriod     = 20 * time.Second                       // the Indexer closes connections that do not answer its pings
	bookKeepDepth    = 100000                                 // the local book keeps every level the Indexer sends
	crossLogInterval = 100                                    // log every n-th crossed book repair
	namespaceUUID    = "0f9da948-a6fb-4c45-9edc-4685c3f3317d" // namespace of the Indexer order and subaccount uuids
	usdc             = "USDC"
)

// timeFrameMap maps the standard timeframes to the Indexer candle resolutions.
var timeFrameMap = map[string]string{
	"1m": "1MIN", "5m": "5MINS", "15m": "15MINS", "30m": "30MINS", "1h": "1HOUR", "4h": "4HOURS", "1d": "1DAY",
}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
