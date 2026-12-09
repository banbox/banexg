package webull

import "github.com/banbox/banexg"

// HostApi is the only HTTP host key: trading, accounts, instruments and market data share it.
const HostApi = "api"

// Site values (Options[banexg.OptSite]) select the Webull deployment of the account; empty is the US one.
const (
	SiteHK = "hk"
	SiteJP = "jp"
	SiteSG = "sg"
	SiteTH = "th"
	SiteAU = "au"
	SiteMY = "my"
	SiteUK = "uk"
	SiteEU = "eu"
)

// Option and param keys specific to Webull.
const (
	// banexg.OptSymbols restricts LoadMarkets to these standard symbols instead of listing the whole market.
	// ParamAccountID overrides the Webull account_id of one call (default: Credential.UID, else the first account).
	ParamAccountID = "account_id"
)

const (
	MethodGetAccounts    = "getAccounts"
	MethodGetBalance     = "getBalance"
	MethodGetPositions   = "getPositions"
	MethodGetInstruments = "getInstruments"
	MethodPostOrder      = "postOrder"
	MethodReplaceOrder   = "replaceOrder"
	MethodCancelOrder    = "cancelOrder"
	MethodGetOrder       = "getOrder"
	MethodGetOpenOrders  = "getOpenOrders"
	MethodGetOrderHist   = "getOrderHistory"
	MethodGetSnapshots   = "getSnapshots"
	MethodGetDepth       = "getDepth"
	MethodPostBars       = "postBars"
)

// Webull instrument categories.
const (
	CatUSStock = "US_STOCK"
	CatUSETF   = "US_ETF"
	CatHKStock = "HK_STOCK"
	CatHKETF   = "HK_ETF"
	CatCNStock = "CN_STOCK"
)

// Webull order types.
const (
	WbMarket         = "MARKET"
	WbLimit          = "LIMIT"
	WbStop           = "STOP_LOSS"
	WbStopLimit      = "STOP_LOSS_LIMIT"
	WbTrailingStop   = "TRAILING_STOP_LOSS"
	WbEnhancedLimit  = "ENHANCED_LIMIT"
	WbAtAuction      = "AT_AUCTION"
	WbAtAuctionLimit = "AT_AUCTION_LIMIT"
	WbOddLotLimit    = "ODD_LOT_LIMIT"
	WbMarketOnOpen   = "MARKET_ON_OPEN"
	WbMarketOnClose  = "MARKET_ON_CLOSE"
)

const (
	maxClientIDLen = 32 // client_order_id limit
	instrumentPage = 100
	snapshotChunk  = 20   // symbols per snapshot request (same cap as bars)
	barsChunk      = 1200 // maximum count per bars request (M1: 1650)
	defBarsLimit   = 200
	ordersWindow   = 30 // days queried by FetchOrders when since<=0
)

var (
	// defRegions are the regions listed per site.
	defRegions = map[string][]string{"": {"US"}, SiteHK: {"US", "HK"}}

	// barSessions maps banexg.ParamSession to trading_sessions of the bars (US only).
	barSessions = map[string]string{
		banexg.SessionPre: "PRE", banexg.SessionRegular: "RTH", banexg.SessionPost: "ATH", banexg.SessionNight: "OVN",
		banexg.OrdSessionExt: "PRE,RTH,ATH", banexg.OrdSessionAll: "PRE,RTH,ATH,OVN",
	}

	// orderTypeMap maps banexg order types to Webull ones; the Webull names are accepted case-insensitively as well.
	orderTypeMap = map[string]string{
		banexg.OdTypeMarket:             WbMarket,
		banexg.OdTypeLimit:              WbLimit,
		banexg.OdTypeStopLimit:          WbStopLimit,
		banexg.OdTypeStopMarket:         WbStop,
		banexg.OdTypeTrailingStopMarket: WbTrailingStop,
		"enhanced_limit":                WbEnhancedLimit,
		"at_auction":                    WbAtAuction,
		"at_auction_limit":              WbAtAuctionLimit,
		"odd_lot_limit":                 WbOddLotLimit,
		"market_on_open":                WbMarketOnOpen,
		"market_on_close":               WbMarketOnClose,
	}

	// baseTypeMap maps Webull order types back to banexg ones (others are lower-cased).
	baseTypeMap = map[string]string{
		WbMarket:       banexg.OdTypeMarket,
		WbLimit:        banexg.OdTypeLimit,
		WbStop:         banexg.OdTypeStopMarket,
		WbStopLimit:    banexg.OdTypeStopLimit,
		WbTrailingStop: banexg.OdTypeTrailingStopMarket,
	}

	// statusMap maps Webull order statuses to banexg statuses. Webull has no EXPIRED: expired orders are CANCELLED.
	statusMap = map[string]string{
		"PENDING":        banexg.OdStatusOpen,
		"SUBMITTED":      banexg.OdStatusOpen,
		"PARTIAL_FILLED": banexg.OdStatusPartFilled,
		"FILLED":         banexg.OdStatusFilled,
		"CANCELLED":      banexg.OdStatusCanceled,
		"FAILED":         banexg.OdStatusRejected,
	}

	// micMap maps Webull exchange codes to ISO 10383 MICs.
	micMap = map[string]string{
		"NAS": "XNAS", "NSQ": "XNAS", "NMS": "XNAS", "NYSE": "XNYS", "NYS": "XNYS", "ASE": "XASE", "PSE": "ARCX",
		"BAT": "BATS", "OTC": "OTCM", "PK": "OTCM", "HKG": "XHKG", "SHA": "XSHG", "SZA": "XSHE",
	}

	// timeframes maps banexg timeframes to Webull bar timespans.
	timeframes = map[string]string{
		"1m": "M1", "5m": "M5", "15m": "M15", "30m": "M30", "1h": "M60", "60m": "M60", "2h": "M120", "120m": "M120",
		"4h": "M240", "240m": "M240", "1d": "D", "1w": "W", "1M": "M", "1y": "Y",
	}
)
