package tiger

import "github.com/banbox/banexg"

// HostApi is the only HTTP host key: trading, accounts, contracts and market data share one gateway.
const HostApi = "api"

// Site values (Options[banexg.OptSite]); empty is the global gateway.
const SiteUS = "us" // TradeUP accounts (TBUS licence) use their own domain

// Option and param keys specific to Tiger.
const (
	// banexg.OptSymbols restricts LoadMarkets to these standard symbols (loaded with full contract details).
	// OptDeviceId is sent as device_id (optional).
	OptDeviceId = "DeviceId"
	// OptGrabQuote claims market data access for this device (grab_quote_permission) on the first quote request.
	// It takes the access away from other devices of the same tiger id, so it is off by default.
	OptGrabQuote = "GrabQuote"
	// OptLang is the lang field of requests (default en_US).
	OptLang = "Lang"

	// ParamAccountID overrides the Tiger account number of one call (default: Credential.UID, else the first account).
	ParamAccountID = "account_id"
)

// Wire method names; they are also the Apis keys.
const (
	MethodAccounts    = "accounts"
	MethodAssets      = "assets"
	MethodPrimeAssets = "prime_assets"
	MethodPositions   = "positions"
	MethodOrders      = "orders"
	MethodActiveOrder = "active_orders"
	MethodOrderNo     = "order_no"
	MethodPlaceOrder  = "place_order"
	MethodModifyOrder = "modify_order"
	MethodCancelOrder = "cancel_order"
	MethodContracts   = "contracts"
	MethodSymbolNames = "all_symbol_names"
	MethodBrief       = "quote_real_time"
	MethodKline       = "kline"
	MethodDepth       = "quote_depth"
	MethodCalendar    = "trading_calendar"
	MethodCorpAction  = "corporate_action"
	MethodGrabQuote   = "grab_quote_permission"
)

const (
	apiVersion     = "2.0"
	signType       = "RSA"
	charset        = "UTF-8"
	defLang        = "en_US"
	briefChunk     = 50 // symbols per quote request
	contractChunk  = 50
	klineMaxLimit  = 1200
	defKlineLimit  = 251
	ordersPageSize = 100
	ordersWindow   = 90 // days queried by FetchOrders when since<=0
	typePrime      = "STANDARD"
)

// Tiger markets.
const (
	MktUS = "US"
	MktHK = "HK"
	MktCN = "CN"
	MktSG = "SG"
)

// marketInfo is the static part of a Tiger market; mic is the exchange whose zone and regular session it follows.
type marketInfo struct {
	suffix   string // standard symbol suffix
	currency string
	mic      string
	tick     float64
}

var marketInfos = map[string]marketInfo{
	MktUS: {"US", "USD", "XNYS", 0.01},
	MktHK: {"HK", "HKD", "XHKG", 0.001},
	MktCN: {"", "CNH", "XSHG", 0.01},
	MktSG: {"SG", "SGD", "XSES", 0.001},
}

var (
	// orderTypeMap maps banexg order types to Tiger ones.
	orderTypeMap = map[string]string{
		banexg.OdTypeMarket:             "MKT",
		banexg.OdTypeLimit:              "LMT",
		banexg.OdTypeStopLimit:          "STP_LMT",
		banexg.OdTypeStopMarket:         "STP",
		banexg.OdTypeTrailingStopMarket: "TRAIL",
		"at_auction":                    "AM",
		"at_auction_limit":              "AL",
	}

	// baseTypeMap maps Tiger order types back.
	baseTypeMap = map[string]string{
		"MKT": banexg.OdTypeMarket, "LMT": banexg.OdTypeLimit, "STP": banexg.OdTypeStopMarket,
		"STP_LMT": banexg.OdTypeStopLimit, "TRAIL": banexg.OdTypeTrailingStopMarket,
		"AM": "at_auction", "AL": "at_auction_limit",
	}

	// statusMap maps Tiger order statuses to banexg ones (see tigeropen get_order_status / OrderStatus).
	statusMap = map[string]string{
		"INITIAL": banexg.OdStatusOpen, "NEW": banexg.OdStatusOpen, "PENDINGNEW": banexg.OdStatusOpen,
		"PENDINGSUBMIT": banexg.OdStatusOpen, "SUBMITTED": banexg.OdStatusOpen, "HELD": banexg.OdStatusOpen,
		"PARTIALLYFILLED": banexg.OdStatusPartFilled, "FILLED": banexg.OdStatusFilled,
		"PENDINGCANCEL": banexg.OdStatusCanceling, "CANCELLED": banexg.OdStatusCanceled,
		"INACTIVE": banexg.OdStatusRejected, "REJECTED": banexg.OdStatusRejected, "INVALID": banexg.OdStatusExpired,
		"EXPIRED": banexg.OdStatusExpired,
	}
	// numStatus maps the integer statuses some responses carry (tigeropen order_utils.get_order_status).
	numStatus = map[string]string{
		"-2": "INVALID", "-1": "INITIAL", "2": "SUBMITTED", "3": "PENDINGCANCEL", "4": "CANCELLED", "5": "SUBMITTED",
		"6": "FILLED", "7": "INACTIVE", "8": "PENDINGSUBMIT",
	}

	// micMap maps Tiger exchange names to ISO 10383 MICs.
	micMap = map[string]string{
		"NASDAQ": "XNAS", "NYSE": "XNYS", "AMEX": "XASE", "NYSEARCA": "ARCX", "ARCA": "ARCX", "BATS": "BATS",
		"OTC": "OTCM", "SEHK": "XHKG", "SEHKNTL": "XSHG", "SSE": "XSHG", "SZSE": "XSHE", "SGX": "XSES",
	}

	// timeframes maps banexg timeframes to Tiger kline periods.
	timeframes = map[string]string{
		"1m": "1min", "3m": "3min", "5m": "5min", "10m": "10min", "15m": "15min", "30m": "30min", "45m": "45min",
		"1h": "60min", "60m": "60min", "2h": "2hour", "3h": "3hour", "4h": "4hour", "6h": "6hour",
		"1d": "day", "1w": "week", "1M": "month", "1y": "year",
	}
)
