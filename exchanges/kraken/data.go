package kraken

import (
	"maps"

	"github.com/banbox/banexg"
)

// Host keys. Spot and Futures are independent systems with their own hosts, signatures and API keys.
const (
	HostSpot       = "spot"
	HostFutures    = "futures"
	HostWsSpot     = "ws_spot"
	HostWsSpotAuth = "ws_spot_auth"
	HostWsFutures  = "ws_futures"
)

// Option keys (read from the top level options, or from one account of OptAccCreds) for the Futures API key.
const (
	OptFuturesApiKey = "FuturesApiKey"
	OptFuturesSecret = "FuturesApiSecret"
)

const (
	MethodSpotAssetPairs  = "spotAssetPairs"
	MethodSpotTicker      = "spotTicker"
	MethodSpotDepth       = "spotDepth"
	MethodSpotOHLC        = "spotOHLC"
	MethodSpotBalanceEx   = "spotBalanceEx"
	MethodSpotAddOrder    = "spotAddOrder"
	MethodSpotAmendOrder  = "spotAmendOrder"
	MethodSpotCancelOrder = "spotCancelOrder"
	MethodSpotOpenOrders  = "spotOpenOrders"
	MethodSpotClosedOrder = "spotClosedOrders"
	MethodSpotQueryOrders = "spotQueryOrders"
	MethodSpotWsToken     = "spotWsToken"

	MethodFutInstruments = "futInstruments"
	MethodFutTickers     = "futTickers"
	MethodFutBook        = "futBook"
	MethodFutCandles     = "futCandles"
	MethodFutFunding     = "futFunding"
	MethodFutAccounts    = "futAccounts"
	MethodFutPositions   = "futPositions"
	MethodFutOpenOrders  = "futOpenOrders"
	MethodFutSendOrder   = "futSendOrder"
	MethodFutEditOrder   = "futEditOrder"
	MethodFutCancelOrder = "futCancelOrder"
	MethodFutOrderStatus = "futOrderStatus"
	MethodFutFills       = "futFills"
	MethodFutLevPrefs    = "futLeveragePreferences"
	MethodFutSetLevPref  = "futSetLeveragePreference"
	MethodFutTradingInst = "futTradingInstruments"
)

// Futures private WebSocket feeds (the key of a subscription is the feed name).
const (
	wsFeedFills     = "fills"
	wsFeedOrders    = "open_orders"
	wsFeedPositions = "open_positions"
	wsFeedBalances  = "balances"
	wsFeedHeartbeat = "heartbeat" // public, pushed every 10s: the liveness signal of futures connections
)

// Spot and futures order type names.
const (
	spotLimit      = "limit"
	spotMarket     = "market"
	futLmt         = "lmt"
	futPost        = "post"
	futIoc         = "ioc"
	futMkt         = "mkt"
	futStp         = "stp"
	futTakeProfit  = "take_profit"
	spotFlagPost   = "post"
	spotFlagFcib   = "fcib"
	spotFlagViqc   = "viqc"
	spotTifGTC     = "GTC"
	spotTifIOC     = "IOC"
	futDefaultTick = "last"
)

var (
	// spotIntervals maps banexg timeframes to Spot OHLC interval minutes.
	spotIntervals = map[string]string{"1m": "1", "5m": "5", "15m": "15", "30m": "30", "1h": "60", "4h": "240", "1d": "1440", "1w": "10080", "15d": "21600"}
	// timeFrames is the union of both APIs (only futures serve 12h).
	timeFrames = func() map[string]string {
		res := maps.Clone(spotIntervals)
		res["12h"] = ""
		return res
	}()
	// futResolutions are the chart resolutions of the futures API (same names as banexg timeframes).
	futResolutions = map[string]bool{"1m": true, "5m": true, "15m": true, "30m": true, "1h": true, "4h": true, "12h": true, "1d": true, "1w": true}

	// legacyCodes maps Kraken's legacy prefixed asset ids to standard codes (everything else is used as is).
	legacyCodes = map[string]string{
		"XXBT": "BTC", "XBT": "BTC", "XETH": "ETH", "XLTC": "LTC", "XXRP": "XRP", "XXLM": "XLM", "XXDG": "DOGE", "XDG": "DOGE",
		"XZEC": "ZEC", "XXMR": "XMR", "XETC": "ETC", "XMLN": "MLN", "XREP": "REP", "XXTZ": "XTZ",
		"ZUSD": "USD", "ZEUR": "EUR", "ZGBP": "GBP", "ZCAD": "CAD", "ZJPY": "JPY", "ZAUD": "AUD",
	}
)

// triggerSignals maps ParamTriggerBy to Kraken Futures triggerSignal.
var triggerSignals = map[string]string{banexg.TriggerByLast: "last", banexg.TriggerByMark: "mark", banexg.TriggerByIndex: "spot"}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
