package massive

import "github.com/banbox/banexg"

// Host keys. Massive (formerly Polygon.io, renamed 2025-10-30) serves REST from api.massive.com and the
// websockets from socket.massive.com (real-time) / delayed.massive.com (15 minutes delayed). The old
// api.polygon.io / socket.polygon.io / delayed.polygon.io hosts still answer with the same keys; point OptHosts at them if needed.
const (
	HostRest      = "rest"
	HostWsRT      = "ws_rt"
	HostWsDelayed = "ws_delayed"
)

// Option and param keys specific to Massive.
const (
	// banexg.OptFeed selects the websocket cluster: FeedRealtime (default) or FeedDelayed. banexg.ParamFeed overrides it per call.
	// banexg.OptAssets picks the asset classes LoadMarkets loads (stock, etf; default both). OptTypes names Massive's own
	// comma separated reference ticker types instead, and wins.
	OptTypes = "Types"
	// banexg.OptSymbols limits LoadMarkets to these symbols (one request each); ParamSymbols does the same per call.
	// banexg.OptMinIntervalMs is the minimum milliseconds between REST calls (default 50; free Basic plans allow 5 calls/minute: use 12000).
)

const (
	FeedRealtime = "realtime"
	FeedDelayed  = "delayed"
)

const (
	MethodGetTickers   = "getTickers"
	MethodGetAggs      = "getAggs"
	MethodGetSnapshot  = "getSnapshot"
	MethodGetSnapshots = "getSnapshots"
	MethodGetLastQuote = "getLastQuote"
	MethodGetSplits    = "getSplits"
	MethodGetDividends = "getDividends"
	MethodGetHolidays  = "getHolidays"
	MethodGetIncome    = "getIncome"
	MethodGetBalance   = "getBalance"
	MethodGetCashflow  = "getCashflow"
	MethodGetRatios    = "getRatios"
)

// Websocket event types, which double as the channel prefixes of subscriptions ("T.AAPL").
const (
	WsChanTrades = "T"
	WsChanQuotes = "Q"
	WsChanMinute = "AM"
)

const (
	usdCode      = "USD"
	symbolSuffix = ".US"
	// firstDay is the start of Massive stock history (2003-09-10).
	firstDay = "2003-09-10"
	// overnightFrom is the first trade date of the 24/5 calendar: the week starts at 9:00 PM ET on Sunday, a trade
	// date begins at 9:00 PM ET on the evening before and daily bars are stamped with that time.
	overnightFrom = "2026-12-07"
	overnightMin  = 21 * 60 // the overnight session opens at 9:00 PM ET on the evening before
)

// assetTypes are the reference ticker types of an asset class: common stock and ADR; ETF, ETN, single-stock ETF.
var assetTypes = map[string]string{banexg.AssetStock: "CS,ADRC", banexg.AssetETF: "ETF,ETN,ETS"}

// etfTypes are the ticker types that map to banexg.AssetETF; the others are stocks.
var etfTypes = map[string]bool{"ETF": true, "ETN": true, "ETS": true, "ETV": true}

// holidayExgs maps a MIC to the exchange name of the market holidays endpoint (NYSE group, NASDAQ, OTC).
var holidayExgs = map[string]string{"": "NYSE", "XNYS": "NYSE", "ARCX": "NYSE", "XASE": "NYSE", "BATS": "NYSE", "XNAS": "NASDAQ", "OTCM": "OTC"}
