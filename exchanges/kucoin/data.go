package kucoin

import "github.com/banbox/banexg"

// Host keys. KuCoin serves spot and futures from two REST domains; websocket endpoints are dynamic
// (returned by the bullet token endpoints) so they have no host key.
const (
	HostSpot    = "spot"
	HostFutures = "futures"
)

// Perpetual contract type of /api/v1/contracts/active (FFWCSX: perpetual swap; others are dated futures).
const contractPerp = "FFWCSX"

// codeOK is the success code of every KuCoin REST response body.
const codeOK = "200000"

// defOrderLeverage is sent for futures orders that carry no explicit leverage (KuCoin requires the field).
const defOrderLeverage = 1

// Native order fields consumed by this package.
const (
	paramStopPriceType = "stopPriceType"
)

// MethodXXX are the Apis table keys.
const (
	MethodSpotBullet      = "spotBullet"
	MethodSpotBulletPriv  = "spotBulletPriv"
	MethodFutBullet       = "futBullet"
	MethodFutBulletPriv   = "futBulletPriv"
	MethodSpotGetSymbols  = "spotGetSymbols"
	MethodSpotGetTickers  = "spotGetTickers"
	MethodSpotGetBook     = "spotGetBook"
	MethodSpotGetCandles  = "spotGetCandles"
	MethodSpotGetAccounts = "spotGetAccounts"
	MethodSpotPostOrder   = "spotPostOrder"
	MethodSpotGetOrder    = "spotGetOrder"
	MethodSpotGetOrderCli = "spotGetOrderCli"
	MethodSpotDelOrder    = "spotDelOrder"
	MethodSpotDelOrderCli = "spotDelOrderCli"
	MethodSpotAlterOrder  = "spotAlterOrder"
	MethodSpotGetOpen     = "spotGetOpen"
	MethodSpotGetOpenSyms = "spotGetOpenSyms"
	MethodSpotGetDone     = "spotGetDone"
	MethodSpotGetFills    = "spotGetFills"
	MethodFutGetContracts = "futGetContracts"
	MethodFutGetTickers   = "futGetTickers"
	MethodFutGetBook      = "futGetBook"
	MethodFutGetCandles   = "futGetCandles"
	MethodFutGetFunding   = "futGetFunding"
	MethodFutGetFundHist  = "futGetFundHist"
	MethodFutGetRiskLimit = "futGetRiskLimit"
	MethodFutGetAccount   = "futGetAccount"
	MethodFutGetPositions = "futGetPositions"
	MethodFutPostOrder    = "futPostOrder"
	MethodFutGetOrder     = "futGetOrder"
	MethodFutGetOrderCli  = "futGetOrderCli"
	MethodFutDelOrder     = "futDelOrder"
	MethodFutDelOrderCli  = "futDelOrderCli"
	MethodFutGetOrders    = "futGetOrders"
	MethodFutGetStops     = "futGetStops"
	MethodFutGetFills     = "futGetFills"
	MethodFutGetCrossLev  = "futGetCrossLev"
	MethodFutPostCrossLev = "futPostCrossLev"
	MethodFutPostMargin   = "futPostMargin"
)

// Websocket topics (see the KuCoin classic websocket docs). A subscription key is "<topic>:<arg>".
const (
	topicSpotBook5   = "/spotMarket/level2Depth5"
	topicSpotBook50  = "/spotMarket/level2Depth50"
	topicSpotTrade   = "/market/match"
	topicSpotCandle  = "/market/candles"
	topicSpotOrders  = "/spotMarket/tradeOrdersV2"
	topicSpotBalance = "/account/balance"
	topicFutBook5    = "/contractMarket/level2Depth5"
	topicFutBook50   = "/contractMarket/level2Depth50"
	topicFutTrade    = "/contractMarket/execution"
	topicFutCandle   = "/contractMarket/limitCandle"
	topicFutInstr    = "/contract/instrument"
	topicFutOrders   = "/contractMarket/tradeOrders"
	topicFutBalance  = "/contractAccount/wallet"
	topicFutPosition = "/contract/positionAll"

	wsKeySep = ":"
)

var (
	// spotTFMap and futTFMap map banexg timeframes to KuCoin candle types (spot) and minutes (futures REST).
	spotTFMap = map[string]string{"1m": "1min", "3m": "3min", "5m": "5min", "15m": "15min", "30m": "30min",
		"1h": "1hour", "2h": "2hour", "4h": "4hour", "6h": "6hour", "8h": "8hour", "12h": "12hour",
		"1d": "1day", "1w": "1week", "1M": "1month"}
	futTFMap = map[string]int{"1m": 1, "5m": 5, "15m": 15, "30m": 30, "1h": 60, "2h": 120, "4h": 240,
		"8h": 480, "12h": 720, "1d": 1440, "1w": 10080}
	// futWsTFMap are the futures websocket candle types (the REST minutes map has no equivalent names).
	futWsTFMap = map[string]string{"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "1hour",
		"2h": "2hour", "4h": "4hour", "8h": "8hour", "12h": "12hour", "1d": "1day", "1w": "1week"}

	tifMap = map[string]string{
		banexg.TimeInForceGTC: "GTC",
		banexg.TimeInForceIOC: "IOC",
		banexg.TimeInForceFOK: "FOK",
	}
)

// stopPriceTypes maps ParamTriggerBy to stopPriceType.
var stopPriceTypes = map[string]string{banexg.TriggerByLast: "TP", banexg.TriggerByMark: "MP", banexg.TriggerByIndex: "IP"}

// MethodServerTime is the public time endpoint (see FetchServerTime).
const MethodServerTime = "serverTime"
