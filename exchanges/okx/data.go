package okx

import "github.com/banbox/banexg"

const (
	HostPublic     = "public"
	HostPrivate    = "private"
	HostWsPublic   = "ws_public"
	HostWsPrivate  = "ws_private"
	HostWsBusiness = "ws_business"
)

// OKX API field keys
const (
	FldInstType        = "instType"
	FldInstId          = "instId"
	FldInstFamily      = "instFamily"
	FldUly             = "uly"
	FldMgnMode         = "mgnMode"
	FldTdMode          = "tdMode"
	FldPosSide         = "posSide"
	FldOrdType         = "ordType"
	FldSide            = "side"
	FldSz              = "sz"
	FldPx              = "px"
	FldOrdId           = "ordId"
	FldClOrdId         = "clOrdId"
	FldCcy             = "ccy"
	FldLever           = "lever"
	FldBar             = "bar"
	FldLimit           = "limit"
	FldAfter           = "after"
	FldBefore          = "before"
	FldBegin           = "begin"
	FldEnd             = "end"
	FldType            = "type"
	FldChannel         = "channel"
	FldTgtCcy          = "tgtCcy"
	FldNewSz           = "newSz"
	FldNewPx           = "newPx"
	FldReduceOnly      = "reduceOnly"
	FldCloseFraction   = "closeFraction"
	FldTag             = "tag"
	FldBanAmend        = "banAmend"
	FldPxAmendType     = "pxAmendType"
	FldStpMode         = "stpMode"
	FldAlgoId          = "algoId"
	FldAlgoClOrdId     = "algoClOrdId"
	FldTpTriggerPx     = "tpTriggerPx"
	FldTpOrdPx         = "tpOrdPx"
	FldSlTriggerPx     = "slTriggerPx"
	FldSlOrdPx         = "slOrdPx"
	FldTpTriggerPxType = "tpTriggerPxType"
	FldSlTriggerPxType = "slTriggerPxType"
	FldTriggerPx       = "triggerPx"
	FldOrderPx         = "orderPx"
	FldOrdPx           = "ordPx"
	FldCallbackRatio   = "callbackRatio"
	FldCallbackSpread  = "callbackSpread"
	FldActivePx        = "activePx"
	FldSzLimit         = "szLimit"
	FldPxLimit         = "pxLimit"
	FldTimeInterval    = "timeInterval"
	FldTradeQuoteCcy   = "tradeQuoteCcy"
)

// OKX WebSocket channel names
const (
	WsChanTrades          = "trades"
	WsChanBooks           = "books"
	WsChanBooks5          = "books5"
	WsChanBalancePosition = "balance_and_position"
	WsChanPositions       = "positions"
	WsChanOrders          = "orders"
	WsChanOrdersAlgo      = "orders-algo" // Algo orders channel (trigger/conditional/oco/twap/move_order_stop)
	WsChanMarkPrice       = "mark-price"
	WsChanCandlePrefix    = "candle"
)

// OKX instType values
const (
	InstTypeSpot    = "SPOT"
	InstTypeMargin  = "MARGIN"
	InstTypeSwap    = "SWAP"
	InstTypeFutures = "FUTURES"
	InstTypeOption  = "OPTION"
)

// OKX tdMode values
const (
	TdModeCash = "cash"
)

// OKX special values
const (
	TgtCcyQuote = "quote_ccy"
	TgtCcyBase  = "base_ccy"
	InstIdAny   = "ANY"
)

var (
	timeFrameMap = map[string]string{
		"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m",
		"1h": "1H", "2h": "2H", "4h": "4H",
		// bars of 6H and above open at UTC+8 by default; the utc suffix aligns them with other exchanges
		"6h": "6Hutc", "12h": "12Hutc", "1d": "1Dutc", "1w": "1Wutc", "1M": "1Mutc",
	}

	orderStatusMap = map[string]string{
		"live":             banexg.OdStatusOpen,
		"partially_filled": banexg.OdStatusPartFilled,
		"filled":           banexg.OdStatusFilled,
		"cancelling":       banexg.OdStatusCanceling,
		"canceled":         banexg.OdStatusCanceled,
		"mmp_canceled":     banexg.OdStatusCanceled,
	}

	orderTypeMap = map[string]string{
		banexg.OdTypeLimit:  "limit",
		banexg.OdTypeMarket: "market",
	}

	okxOrderTypeMap = map[string]string{
		"limit":     banexg.OdTypeLimit,
		"market":    banexg.OdTypeMarket,
		"post_only": banexg.OdTypeLimit,
	}

	algoOrderStatusMap = map[string]string{
		"live":                banexg.OdStatusOpen,
		"pause":               banexg.OdStatusOpen,
		"partially_effective": banexg.OdStatusPartFilled,
		"effective":           banexg.OdStatusFilled,
		"canceled":            banexg.OdStatusCanceled,
		"order_failed":        banexg.OdStatusRejected,
	}
)

const (
	MethodPublicGetInstruments             = "publicGetInstruments"
	MethodMarketGetTicker                  = "marketGetTicker"
	MethodMarketGetTickers                 = "marketGetTickers"
	MethodMarketGetBooks                   = "marketGetBooks"
	MethodMarketGetBooksFull               = "marketGetBooksFull"
	MethodMarketGetCandles                 = "marketGetCandles"
	MethodMarketGetHistoryCandles          = "marketGetHistoryCandles"
	MethodMarketGetMarkPriceCandles        = "marketGetMarkPriceCandles"
	MethodMarketGetHistoryMarkPriceCandles = "marketGetHistoryMarkPriceCandles"
	MethodMarketGetIndexCandles            = "marketGetIndexCandles"
	MethodMarketGetHistoryIndexCandles     = "marketGetHistoryIndexCandles"
	MethodPublicGetUnderlying              = "publicGetUnderlying"
	MethodPublicGetOptSummary              = "publicGetOptSummary"
	MethodPublicGetFundingRate             = "publicGetFundingRate"
	MethodPublicGetFundingRateHistory      = "publicGetFundingRateHistory"
	MethodPublicGetPositionTiers           = "publicGetPositionTiers"
	MethodAccountGetBalance                = "accountGetBalance"
	MethodAccountGetConfig                 = "accountGetConfig"
	MethodAccountGetBills                  = "accountGetBills"
	MethodAccountGetBillsArchive           = "accountGetBillsArchive"
	MethodAccountGetPositions              = "accountGetPositions"
	MethodAccountGetLeverageInfo           = "accountGetLeverageInfo"
	MethodAccountGetPositionTiers          = "accountGetPositionTiers"
	MethodAccountSetLeverage               = "accountSetLeverage"
	MethodAccountSetPositionMode           = "accountSetPositionMode"
	MethodTradePostOrder                   = "tradePostOrder"
	MethodTradePostCancelOrder             = "tradePostCancelOrder"
	MethodTradePostAmendOrder              = "tradePostAmendOrder"
	MethodTradeGetOrder                    = "tradeGetOrder"
	MethodTradeGetOrdersPending            = "tradeGetOrdersPending"
	MethodTradeGetOrdersHistory            = "tradeGetOrdersHistory"
	MethodTradeGetOrdersHistoryArchive     = "tradeGetOrdersHistoryArchive"
	MethodTradePostOrderAlgo               = "tradePostOrderAlgo"
	MethodTradePostCancelAlgos             = "tradePostCancelAlgos"
	MethodTradePostAmendAlgos              = "tradePostAmendAlgos"
	MethodTradeGetOrderAlgo                = "tradeGetOrderAlgo"
	MethodTradeGetOrdersAlgoPending        = "tradeGetOrdersAlgoPending"
	MethodTradeGetOrdersAlgoHistory        = "tradeGetOrdersAlgoHistory"
)

// params and options specific to this exchange
const (
	ParamBanAmend    = "banAmend"
	ParamPxAmendType = "pxAmendType"
)

// triggerPxTypes maps ParamTriggerBy to tpTriggerPxType/slTriggerPxType.
var triggerPxTypes = map[string]string{banexg.TriggerByLast: "last", banexg.TriggerByIndex: "index", banexg.TriggerByMark: "mark"}

var venueSpec = banexg.VenueSpec{
	Params: map[string][]banexg.ParamDoc{
		banexg.ApiCreateOrder: {
			{Key: banexg.ParamMarginMode, Doc: "contracts and margin: cross or isolated, default the mode set by SetMarginMode"},
			{Key: banexg.ParamAlgoOrder, Doc: "send as algo order; implied by trigger, stop and trailing types or sl/tp prices"},
			{Key: banexg.ParamTriggerBy, Doc: "algo orders: last, mark or index"},
			{Key: ParamBanAmend, Doc: "reject instead of reducing the size of a market order"},
			{Key: ParamPxAmendType, Doc: "0 reject an out-of-band price, 1 amend it"},
			{Key: FldTradeQuoteCcy, Doc: "spot: quote currency to trade with, default the market quote"},
		},
		banexg.ApiFetchOpenOrders: {
			{Key: banexg.ParamAlgoOrder, Doc: "query algo orders"},
			{Key: FldOrdType, Doc: "with algoOrder: one algo ordType instead of all"},
		},
		banexg.ApiFetchIncomeHistory: {
			{Key: banexg.ParamCursor, Doc: "bill id: return records older than it"},
			{Key: banexg.ParamArchive, Doc: "use the 3 month archive endpoint"},
		},
	},
}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
