package zerodha

import "github.com/banbox/banexg"

// Host keys.
const (
	HostRest = "rest"
	HostWs   = "ws"
	HostWww  = "login"
)

// Methods (keys of Apis).
const (
	MethodSession     = "session"
	MethodInstruments = "instruments"
	MethodQuote       = "quote"
	MethodHistorical  = "historical"
	MethodMargins     = "margins"
	MethodPositions   = "positions"
	MethodHoldings    = "holdings"
	MethodOrders      = "orders"
	MethodOrderHist   = "orderHistory"
	MethodPlaceOrder  = "placeOrder"
	MethodModifyOrder = "modifyOrder"
	MethodCancelOrder = "cancelOrder"
)

// Option and param keys specific to Zerodha.
const (
	// ParamProduct is the Kite product: CNC (equity delivery, default for stocks), MIS (intraday), NRML (F&O carry,
	// default for futures and options) or MTF.
	ParamProduct = "product"
	// ParamVariety is the order variety: regular (default), amo, co, iceberg or auction.
	ParamVariety = "variety"
	// ParamValidityTTL is the lifespan in minutes of orders with timeInForce TTL.
	ParamValidityTTL = "validityTtl"
	// ParamDisclosedQty is the disclosed quantity of equity orders, in shares.
	ParamDisclosedQty = "disclosedQuantity"
	// ParamIcebergLegs / ParamIcebergQty: number of legs (2-50) and quantity per leg of iceberg orders.
	ParamIcebergLegs = "icebergLegs"
	ParamIcebergQty  = "icebergQuantity"
	// ParamAuctionNumber is the auction number of auction variety orders.
	ParamAuctionNumber = "auctionNumber"
	// ParamMarketProtection is the market protection of MARKET and SL-M orders: -1 automatic (the default), or 1-100
	// percent; 0 sends none.
	ParamMarketProtection = "marketProtection"
	// ParamAutoSlice splits orders above the exchange freeze quantity into several orders.
	ParamAutoSlice = "autoslice"
	// ParamParentOrderID is the parent order id needed to modify or cancel the open second leg of a cover order.
	ParamParentOrderID = "parentOrderId"
	// ParamHoldings makes FetchPositions return the demat holdings instead of the day / F&O positions.
	ParamHoldings = "holdings"
)

const (
	exgNSE = "NSE"
	exgBSE = "BSE"
	exgNFO = "NFO"
	exgBFO = "BFO"

	micNSE = "XNSE"
	micBSE = "XBOM"

	suffixNS = ".NS"
	suffixBO = ".BO"

	inrCode = "INR"

	varietyRegular = "regular"
	varietyCover   = "co"
	productCNC     = "CNC"
	productNRML    = "NRML"

	apiVersion = "3"
	dayMS      = 24 * 3600 * 1000
)

// exchangeInfo describes how a Kite exchange maps to the standard symbol suffix and MIC. Derivatives of NFO and BFO
// settle on the exchange of their cash market.
type exchangeInfo struct{ suffix, mic string }

var exchanges = map[string]exchangeInfo{
	exgNSE: {suffixNS, micNSE},
	exgBSE: {suffixBO, micBSE},
	exgNFO: {suffixNS, micNSE},
	exgBFO: {suffixBO, micBSE},
}

// Kite order statuses mapped to banexg ones; unknown interim states count as open.
var statusMap = map[string]string{
	"COMPLETE":                  banexg.OdStatusFilled,
	"CANCELLED":                 banexg.OdStatusCanceled,
	"REJECTED":                  banexg.OdStatusRejected,
	"CANCEL PENDING":            banexg.OdStatusCanceling,
	"OPEN":                      banexg.OdStatusOpen,
	"TRIGGER PENDING":           banexg.OdStatusOpen,
	"PUT ORDER REQ RECEIVED":    banexg.OdStatusOpen,
	"VALIDATION PENDING":        banexg.OdStatusOpen,
	"OPEN PENDING":              banexg.OdStatusOpen,
	"MODIFY VALIDATION PENDING": banexg.OdStatusOpen,
	"MODIFY PENDING":            banexg.OdStatusOpen,
	"AMO REQ RECEIVED":          banexg.OdStatusOpen,
	"MODIFIED":                  banexg.OdStatusOpen,
}

// Order types: banexg -> Kite and back.
var (
	kiteOrderType = map[string]string{
		banexg.OdTypeLimit:      "LIMIT",
		banexg.OdTypeMarket:     "MARKET",
		banexg.OdTypeStopLimit:  "SL",
		banexg.OdTypeStopMarket: "SL-M",
	}
	bexOrderType = map[string]string{
		"LIMIT":  banexg.OdTypeLimit,
		"MARKET": banexg.OdTypeMarket,
		"SL":     banexg.OdTypeStopLimit,
		"SL-M":   banexg.OdTypeStopMarket,
	}
)

// timeFrames maps banexg timeframes to Kite candle intervals.
var timeFrames = map[string]string{
	"1m": "minute", "3m": "3minute", "5m": "5minute", "10m": "10minute", "15m": "15minute", "30m": "30minute",
	"60m": "60minute", "1h": "60minute", "1d": "day",
}

// maxDays is the most days one candle request of an interval may span.
var maxDays = map[string]int64{
	"minute": 60, "3minute": 100, "5minute": 100, "10minute": 100, "15minute": 200, "30minute": 200, "60minute": 400, "day": 2000,
}
