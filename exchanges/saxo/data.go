package saxo

import "github.com/banbox/banexg"

// Host keys. rest is the OpenAPI gateway, stream the HTTPS base of the streaming service (the websocket
// URL is derived from it), auth the OAuth2 server.
const (
	HostRest   = "rest"
	HostStream = "stream"
	HostAuth   = "auth"
)

// Options of this adapter (besides the common banexg options).
const (
	OptRedirectUri = "RedirectUri" // redirect_uri of the app, sent with token refreshes when set
	OptFractional  = "Fractional"  // bool: stock amounts may have decimals (account enabled for fractional trading), default false
)

// Saxo AssetTypes handled by this adapter.
const (
	atStock  = "Stock"
	atFxSpot = "FxSpot"
)

// Adapter specific params of CreateOrder / EditOrder / FetchOHLCV (documented in readme.md).
const (
	ParamManualOrder = "manualOrder" // ManualOrder flag of the order, default false (automated)
	ParamRequestID   = "requestId"   // x-request-id header, lets identical orders pass the 15s duplicate guard
	ParamAccountKey  = "accountKey"  // account key of this call
)

const (
	MethodExchanges     = "exchanges"
	MethodDetails       = "details"
	MethodSchedule      = "schedule"
	MethodInfoPrice     = "infoPrice"
	MethodInfoPriceList = "infoPriceList"
	MethodChart         = "chart"
	MethodClient        = "client"
	MethodAccounts      = "accounts"
	MethodBalance       = "balance"
	MethodNetPositions  = "netPositions"
	MethodOrdersMe      = "ordersMe"
	MethodOrderGet      = "orderGet"
	MethodActivities    = "activities"
	MethodPlaceOrder    = "placeOrder"
	MethodPatchOrder    = "patchOrder"
	MethodCancelOrder   = "cancelOrder"
	MethodSubPrices     = "subPrices"
	MethodSubPricesDel  = "subPricesDel"
	MethodSubBalance    = "subBalance"
	MethodSubBalanceDel = "subBalanceDel"
	MethodSubEnsDel     = "subEnsDel"
	MethodSubEns        = "subEns"
	MethodReauth        = "reauth"
)

// Saxo order types (PlaceableOrderType) and durations.
const (
	otMarket       = "Market"
	otLimit        = "Limit"
	otStop         = "Stop"
	otStopIfTraded = "StopIfTraded"
	otStopLimit    = "StopLimit"
	otTrailing     = "TrailingStop"
	otTrailingIfT  = "TrailingStopIfTraded"
)

// odTypeIn maps banexg order types to Saxo types: [forex, other]. Stop orders of stocks must be
// "...IfTraded" (triggered by trades), forex stops by the quote.
var odTypeIn = map[string][2]string{
	banexg.OdTypeMarket:             {otMarket, otMarket},
	banexg.OdTypeLimit:              {otLimit, otLimit},
	banexg.OdTypeStopLimit:          {otStopLimit, otStopLimit},
	banexg.OdTypeStopMarket:         {otStop, otStopIfTraded},
	banexg.OdTypeTrailingStopMarket: {otTrailing, otTrailingIfT},
}

// odTypeOut maps Saxo order types (OpenOrderType, OrderType of activities) back to banexg order types.
var odTypeOut = map[string]string{
	otMarket: banexg.OdTypeMarket, "MarketDefault": banexg.OdTypeMarket, otLimit: banexg.OdTypeLimit,
	otStop: banexg.OdTypeStopMarket, otStopIfTraded: banexg.OdTypeStopMarket,
	otStopLimit: banexg.OdTypeStopLimit, otTrailing: banexg.OdTypeTrailingStopMarket,
	otTrailingIfT: banexg.OdTypeTrailingStopMarket,
}

// tifToDuration maps banexg time in force to Saxo DurationType.
var tifToDuration = map[string]string{
	"DAY": "DayOrder", banexg.TimeInForceGTC: "GoodTillCancel", banexg.TimeInForceIOC: "ImmediateOrCancel",
	banexg.TimeInForceFOK: "FillOrKill", banexg.TimeInForceGTD: "GoodTillDate",
}

var durationToTif = map[string]string{
	"DayOrder": "DAY", "GoodTillCancel": banexg.TimeInForceGTC, "ImmediateOrCancel": banexg.TimeInForceIOC,
	"FillOrKill": banexg.TimeInForceFOK, "GoodTillDate": banexg.TimeInForceGTD,
}

// horizons maps banexg timeframes to chart Horizon minutes (chart/v3 supported values).
var horizons = map[string]string{
	"1m": "1", "2m": "2", "3m": "3", "5m": "5", "10m": "10", "15m": "15", "30m": "30", "1h": "60", "2h": "120", "3h": "180",
	"4h": "240", "5h": "300", "6h": "360", "8h": "480", "1d": "1440", "1w": "10080", "1M": "43200",
}
