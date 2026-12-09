package alpaca

import "github.com/banbox/banexg"

// Host keys. Trading API (account, orders, assets, calendar) and Market Data API are separate hosts;
// the websocket hosts are the market data stream (the feed is appended to the path) and the trade updates stream.
const (
	HostTrade  = "trade"
	HostData   = "data"
	HostWsData = "ws_data"
	HostWsTrd  = "ws_trade"
)

// Option and param keys specific to Alpaca.
const (
// banexg.OptFeed is the default market data feed (iex/sip/delayed_sip/boats/overnight/otc; "test" for the websocket test stream).
// Empty lets REST pick the account default; the market data websocket falls back to iex.
// banexg.ParamFeed overrides the market data feed of one call.
)

// Alpaca time in force values.
const (
	TifDay = "day"
	TifGTC = "gtc"
	TifOPG = "opg"
	TifCLS = "cls"
	TifIOC = "ioc"
	TifFOK = "fok"
)

// Alpaca order types.
const (
	AlpMarket       = "market"
	AlpLimit        = "limit"
	AlpStop         = "stop"
	AlpStopLimit    = "stop_limit"
	AlpTrailingStop = "trailing_stop"
)

const (
	MethodGetAssets      = "getAssets"
	MethodGetAccount     = "getAccount"
	MethodGetPositions   = "getPositions"
	MethodPostOrder      = "postOrder"
	MethodGetOrders      = "getOrders"
	MethodGetOrder       = "getOrder"
	MethodGetOrderByCid  = "getOrderByCid"
	MethodPatchOrder     = "patchOrder"
	MethodDelOrder       = "delOrder"
	MethodGetCalendar    = "getCalendar"
	MethodGetBars        = "getBars"
	MethodGetSnapshots   = "getSnapshots"
	MethodGetLastQuotes  = "getLastQuotes"
	MethodGetCorpActions = "getCorpActions"
)

// Websocket market data channels (subscribe keys) and trade updates stream.
const (
	WsChanTrades = "trades"
	WsChanQuotes = "quotes"
	WsChanBars   = "bars"
	wsTradeStrm  = "trade_updates"
)

const (
	usdCode     = "USD"
	symbolSufix = ".US"
	// firstDay is the start of Alpaca historical data; used as the lower bound when only a limit is given.
	firstDay = "2016-01-01"
)

var (
	// stockTifMap maps banexg time in force values; the Alpaca names (day/opg/cls) are accepted case-insensitively.
	stockTifMap = map[string]string{
		banexg.TimeInForceGTC: TifGTC,
		banexg.TimeInForceIOC: TifIOC,
		banexg.TimeInForceFOK: TifFOK,
		"DAY":                 TifDay,
		"OPG":                 TifOPG,
		"CLS":                 TifCLS,
	}

	// orderTypeMap maps banexg order types to Alpaca types.
	orderTypeMap = map[string]string{
		banexg.OdTypeMarket:             AlpMarket,
		banexg.OdTypeLimit:              AlpLimit,
		banexg.OdTypeStopLimit:          AlpStopLimit,
		banexg.OdTypeStopMarket:         AlpStop,
		banexg.OdTypeTrailingStopMarket: AlpTrailingStop,
		AlpTrailingStop:                 AlpTrailingStop,
	}

	// baseTypeMap maps Alpaca order types back to banexg types.
	baseTypeMap = map[string]string{
		AlpMarket:       banexg.OdTypeMarket,
		AlpLimit:        banexg.OdTypeLimit,
		AlpStop:         banexg.OdTypeStopMarket,
		AlpStopLimit:    banexg.OdTypeStopLimit,
		AlpTrailingStop: banexg.OdTypeTrailingStopMarket,
	}

	// statusMap maps Alpaca order statuses to banexg statuses.
	statusMap = map[string]string{
		"new":                  banexg.OdStatusOpen,
		"accepted":             banexg.OdStatusOpen,
		"pending_new":          banexg.OdStatusOpen,
		"accepted_for_bidding": banexg.OdStatusOpen,
		"pending_review":       banexg.OdStatusOpen,
		"pending_replace":      banexg.OdStatusOpen,
		"held":                 banexg.OdStatusOpen,
		"stopped":              banexg.OdStatusOpen,
		"partially_filled":     banexg.OdStatusPartFilled,
		"filled":               banexg.OdStatusFilled,
		"calculated":           banexg.OdStatusFilled,
		"pending_cancel":       banexg.OdStatusCanceling,
		"canceled":             banexg.OdStatusCanceled,
		"replaced":             banexg.OdStatusCanceled,
		"expired":              banexg.OdStatusExpired,
		"done_for_day":         banexg.OdStatusExpired,
		"rejected":             banexg.OdStatusRejected,
		"suspended":            banexg.OdStatusRejected,
	}

	// micMap maps Alpaca asset exchanges to ISO 10383 MICs; unknown values are kept as they are.
	micMap = map[string]string{
		"NYSE": "XNYS", "NASDAQ": "XNAS", "AMEX": "XASE", "ARCA": "ARCX", "NYSEARCA": "ARCX",
		"BATS": "BATS", "OTC": "OTCM", "TXSE": "TXSE",
	}
)
