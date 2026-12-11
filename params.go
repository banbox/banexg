package banexg

import (
	"strings"
)

const (
	ParamClientOrderId       = "clientOrderId"
	ParamPostOnly            = "postOnly"
	ParamTimeInForce         = "timeInForce"
	ParamTriggerPrice        = "triggerPrice"
	ParamStopLossPrice       = "stopLossPrice"
	ParamTakeProfitPrice     = "takeProfitPrice"
	ParamTrailingDistance    = "trailingDistance" // 追踪止损的绝对价差（价格单位）；百分比用 ParamCallbackRate
	ParamReduceOnly          = "reduceOnly"
	ParamCost                = "cost"
	ParamClosePosition       = "closePosition" // 触发后全部平仓
	ParamActivationPrice     = "activationPrice"
	ParamCallbackRate        = "callbackRate" // 跟踪止损回调百分比
	ParamAlgoOrder           = "algoOrder"
	ParamTag                 = "tag"                 // order label
	ParamComment             = "comment"             // order free text
	ParamSlippage            = "slippage"            // max slippage of a market order as a ratio: 0.01 = 1%
	ParamPriceBound          = "priceBound"          // absolute worst price of a market order
	ParamSelfTradePrevention = "selfTradePrevention" // venue-native mode
	ParamTriggerBy           = "triggerBy"           // TriggerBy*
	ParamTriggerDirection    = "triggerDirection"    // TriggerUp/TriggerDown
	ParamTrailingStep        = "trailingStep"
	ParamTrailing            = "trailing" // bool: the stop trails the price
	ParamStopLossDistance    = "stopLossDistance"
	ParamTakeProfitDistance  = "takeProfitDistance"
	ParamAccountType         = "accountType"
	ParamPriceType           = "priceType" // kline price series: PriceType*
	ParamCursor              = "cursor"    // pagination cursor
	ParamFeed                = "feed"      // market data feed / dataset
	ParamQuoteOnly           = "quoteOnly" // bool, FetchTickers: only the best bid/ask is needed, venues with a lighter endpoint use it (the other Ticker fields may be 0); ignored elsewhere
	ParamLeverage            = "leverage"
	ParamGoodTillDate        = "goodTillDate" // GTD订单到期时间，UTC毫秒（int64）；只到日期的场所由适配器按市场时区取日期
	ParamSession             = "session"      // 订单可成交的时段，取值 OrdSession*
	ParamPositionId          = "positionId"   // 外汇/CFD逐笔持仓：指定要平仓或挂保护单的持仓/成交ID
	ParamMarginMode          = "marginMode"
	ParamSymbol              = "symbol"
	ParamSymbols             = "symbols"
	ParamPositionSide        = "positionSide"
	ParamProxy               = "proxy"
	// Reserved keys: the root consumes ParamAccount ("account", via PopAccName/GetAccName), ParamSymbol, ParamMarket,
	// ParamContract, ParamRetry, ParamNoCache and ParamDebug before requests are signed. Exchange API params with the
	// same wire name (e.g. Gate spot "account") must use a different banexg-level key and be renamed in the signer.
	ParamAccount      = "account"
	ParamBalance      = "balance"
	ParamMarket       = "market"
	ParamContract     = "contract"
	ParamBrokerId     = "brokerId"
	ParamUntil        = "until"
	ParamRetry        = "retry"
	ParamLoopIntv     = "loopIntv"
	ParamDirection    = "direction"
	ParamDebug        = "debug"
	ParamNoCache      = "noCache"
	ParamAfter        = "after"        // Pagination cursor - records after this ID
	ParamBefore       = "before"       // Pagination cursor - records before this ID
	ParamCurrency     = "currency"     // Currency code
	ParamArchive      = "archive"      // Whether to use archive endpoint
	ParamSettleCoins  = "settleCoins"  // Settlement coins for account-scoped queries
	ParamFullSnapshot = "fullSnapshot" // Require a complete result or return an error
)

// Neutral hints: a caller may pass them to every venue. A venue that has the behaviour applies it, every other venue
// ignores the key (the REST pipeline removes them before a request is built, so they never reach a venue's API).
// ParamQuoteOnly is one of them.
const (
	// ParamSettledCash (bool, FetchBalance): report settled wallet cash as Asset.Total, without unrealised profit or
	// margin equity, and keep zero-balance assets, on venues whose balance otherwise mixes them in (binance linear).
	ParamSettledCash = "settledCash"
	// ParamUpdateSpeed (int milliseconds, Watch* streams): the longest push interval the caller wants. A venue with
	// selectable push rates picks its slowest rate that is not slower than this (binance mark prices: <= 1000 selects
	// the 1s stream instead of the default 3s); 0 or absent = the venue default.
	ParamUpdateSpeed = "updateSpeed"
)

// hintParams are removed from the params of every REST request.
var hintParams = [...]string{ParamQuoteOnly, ParamSettledCash, ParamUpdateSpeed}

func EnsureArrStr(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "[]"
	} else if strings.HasPrefix(text, "[") {
		return text
	}
	return strings.Join([]string{"[", text, "]"}, "")
}

type BoolFmt int

const (
	BoolLower BoolFmt = iota
	BoolUpper
	BoolTitle
)

func SetBoolArg(args map[string]interface{}, key string, fmtType BoolFmt) {
	if v, ok := args[key]; ok {
		if b, ok := v.(bool); ok {
			var s string
			switch fmtType {
			case BoolLower:
				if b {
					s = "true"
				} else {
					s = "false"
				}
			case BoolUpper:
				if b {
					s = "TRUE"
				} else {
					s = "FALSE"
				}
			case BoolTitle:
				if b {
					s = "True"
				} else {
					s = "False"
				}
			}
			args[key] = s
		}
	}
}

// AccParams returns request params that carry the account selector of args plus the given key/value pairs.
func AccParams(args map[string]interface{}, kv ...interface{}) map[string]interface{} {
	res := map[string]interface{}{}
	if v, ok := args[ParamAccount]; ok {
		res[ParamAccount] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		res[kv[i].(string)] = kv[i+1]
	}
	return res
}

// NamespaceHash32 is the 32 bit FNV-1a hash of a bot namespace, used to embed the namespace in client order ids.
func NamespaceHash32(namespace string) uint32 {
	var h uint32 = 2166136261
	for _, c := range namespace {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

// Values of ParamPriceType.
const (
	PriceTypeMark         = "mark"
	PriceTypeIndex        = "index"
	PriceTypePremiumIndex = "premiumIndex"
	PriceTypeMid          = "mid"
	PriceTypeBid          = "bid"
	PriceTypeAsk          = "ask"
	PriceTypeLast         = "last"
)
