package oanda

import "github.com/banbox/banexg"

// Host keys: REST and the HTTP chunked streaming servers differ per environment.
const (
	HostRest   = "rest"
	HostStream = "stream"
)

// Order types of the OANDA order request.
const (
	odMarket          = "MARKET"
	odLimit           = "LIMIT"
	odStop            = "STOP"
	odMarketIfTouched = "MARKET_IF_TOUCHED"
	odTakeProfit      = "TAKE_PROFIT"
	odStopLoss        = "STOP_LOSS"
	odTrailingStop    = "TRAILING_STOP_LOSS"
)

// OdTypeMarketIfTouched is the banexg order type of OANDA MARKET_IF_TOUCHED orders (banexg has no constant).
const OdTypeMarketIfTouched = "market_if_touched"

// Adapter specific params of CreateOrder / FetchOHLCV (documented in readme.md).
const (
	ParamPositionFill = "positionFill" // OPEN_ONLY | REDUCE_FIRST | REDUCE_ONLY | DEFAULT
)

// Account state keys cached in Account.Data.
const dataAccInfo = "oanda.info"

const (
	MethodAccounts      = "accounts"
	MethodSummary       = "summary"
	MethodInstruments   = "instruments"
	MethodPricing       = "pricing"
	MethodCandles       = "candles"
	MethodOpenPositions = "openPositions"
	MethodPostOrder     = "postOrder"
	MethodGetOrders     = "getOrders"
	MethodPendingOrders = "pendingOrders"
	MethodGetOrder      = "getOrder"
	MethodPutOrder      = "putOrder"
	MethodCancelOrder   = "cancelOrder"
	MethodTransactions  = "transactions"
	MethodTxIdRange     = "txIdRange"
	MethodTxSinceId     = "txSinceId"
	MethodTxGet         = "txGet"
	MethodPricingStream = "pricingStream"
	MethodTxStream      = "txStream"
)

var (
	timeFrameMap = map[string]string{
		"5s": "S5", "10s": "S10", "15s": "S15", "30s": "S30",
		"1m": "M1", "2m": "M2", "4m": "M4", "5m": "M5", "10m": "M10", "15m": "M15", "30m": "M30",
		"1h": "H1", "2h": "H2", "3h": "H3", "4h": "H4", "6h": "H6", "8h": "H8", "12h": "H12",
		"1d": "D", "1w": "W", "1M": "M",
	}

	// priceComps maps the FetchOHLCV `price` param to the OANDA price component.
	priceComps = map[string]string{"mid": "M", "bid": "B", "ask": "A", "M": "M", "B": "B", "A": "A"}

	// odTypeIn maps banexg order types to OANDA order types.
	odTypeIn = map[string]string{
		banexg.OdTypeMarket:             odMarket,
		banexg.OdTypeLimit:              odLimit,
		banexg.OdTypeStopMarket:         odStop,
		OdTypeMarketIfTouched:           odMarketIfTouched,
		banexg.OdTypeTakeProfitMarket:   odTakeProfit,
		banexg.OdTypeTrailingStopMarket: odTrailingStop,
	}
	// odTypeOut maps OANDA order types back to banexg order types.
	odTypeOut = map[string]string{
		odMarket:          banexg.OdTypeMarket,
		odLimit:           banexg.OdTypeLimit,
		odStop:            banexg.OdTypeStopMarket,
		odMarketIfTouched: OdTypeMarketIfTouched,
		odTakeProfit:      banexg.OdTypeTakeProfitMarket,
		odStopLoss:        banexg.OdTypeStopMarket,
		odTrailingStop:    banexg.OdTypeTrailingStopMarket,
	}
)
