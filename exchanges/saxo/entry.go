package saxo

import (
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func hosts(rest, stream, auth string) map[string]string {
	return map[string]string{HostRest: rest, HostStream: stream, HostAuth: auth}
}

// api declares an endpoint. cost is the rate limiter weight (RateLimit ms per unit).
func api(host, method, path string, cost float64, risky bool) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: cost, Auth: true, Risky: risky, Safe: !risky}
}

func New(options map[string]interface{}) (*Saxo, *errs.Error) {
	exg := &Saxo{
		exchanges: make(map[string]*ExchangeInfo),
		streams:   make(map[string]*stream),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:   "saxo",
				Name: "Saxo Bank",
				// Sessions differ per exchange and instrument; FetchCalendar serves them from the trading schedule.
				NoHoliday: false,
				FullDay:   false,
			},
			// 120 requests per minute per session and service group; orders 1 per second.
			RateLimit:  500,
			Options:    options,
			TimeFrames: horizons,
			Hosts: &banexg.ExgHosts{
				Prod: hosts("https://gateway.saxobank.com/openapi", "https://live-streaming.saxobank.com/oapi/streaming/ws",
					"https://live.logonvalidation.net"),
				Test: hosts("https://gateway.saxobank.com/sim/openapi", "https://sim-streaming.saxobank.com/sim/oapi/streaming/ws",
					"https://sim.logonvalidation.net"),
				Www: "https://www.home.saxo",
				Doc: []string{"https://www.developer.saxo/openapi/learn"},
			},
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodExchanges:     api(HostRest, "GET", "ref/v1/exchanges", 2, false),
				MethodDetails:       api(HostRest, "GET", "ref/v1/instruments/details", 2, false),
				MethodSchedule:      api(HostRest, "GET", "ref/v1/instruments/tradingschedule/{Uic}/{AssetType}", 2, false),
				MethodInfoPrice:     api(HostRest, "GET", "trade/v1/infoprices", 1, false),
				MethodInfoPriceList: api(HostRest, "GET", "trade/v1/infoprices/list", 4, false),
				MethodChart:         api(HostRest, "GET", "chart/v3/charts", 1, false),
				MethodClient:        api(HostRest, "GET", "port/v1/clients/me", 1, false),
				MethodAccounts:      api(HostRest, "GET", "port/v1/accounts/me", 1, false),
				MethodBalance:       api(HostRest, "GET", "port/v1/balances", 2, false),
				MethodNetPositions:  api(HostRest, "GET", "port/v1/netpositions/me", 1, false),
				MethodOrdersMe:      api(HostRest, "GET", "port/v1/orders/me", 1, false),
				MethodOrderGet:      api(HostRest, "GET", "port/v1/orders/{ClientKey}/{OrderId}", 1, false),
				MethodActivities:    api(HostRest, "GET", "cs/v1/audit/orderactivities", 2, false),
				MethodPlaceOrder:    api(HostRest, "POST", "trade/v2/orders", 2, true),
				MethodPatchOrder:    api(HostRest, "PATCH", "trade/v2/orders", 2, true),
				MethodCancelOrder:   api(HostRest, "DELETE", "trade/v2/orders/{OrderIds}", 2, true),
				MethodSubPrices:     api(HostRest, "POST", "trade/v1/prices/subscriptions", 1, false),
				MethodSubPricesDel:  api(HostRest, "DELETE", "trade/v1/prices/subscriptions/{ContextId}/{ReferenceId}", 1, false),
				MethodSubBalance:    api(HostRest, "POST", "port/v1/balances/subscriptions", 1, false),
				MethodSubBalanceDel: api(HostRest, "DELETE", "port/v1/balances/subscriptions/{ContextId}/{ReferenceId}", 1, false),
				MethodSubEnsDel:     api(HostRest, "DELETE", "ens/v1/activities/subscriptions/{ContextId}/{ReferenceId}", 1, false),
				MethodSubEns:        api(HostRest, "POST", "ens/v1/activities/subscriptions", 1, false),
				MethodReauth:        api(HostStream, "PUT", "authorize", 1, false),
			},
			// Token: access token; ApiKey/Secret: app key and secret, needed to refresh it; UID: account key.
			CredKeys: map[string]bool{"Token": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptToken, Doc: "access token (24h developer token or OAuth)"},
					{Key: banexg.OptRefreshToken, Doc: "refreshes the access token, with ApiKey/ApiSecret of the app; per account a key of its credentials"},
					{Key: banexg.OptOnToken, Doc: "persist the rotated tokens here"},
					{Key: banexg.OptUID, Doc: "account key; default the default account of the client"},
					{Key: banexg.OptAssets, Doc: "forex and/or stock (default both)"},
					{Key: banexg.OptExchanges, Doc: "load stocks of these exchanges only (MIC or Saxo ExchangeId)"},
					{Key: OptRedirectUri, Doc: "redirect_uri sent with token refreshes"},
					{Key: OptFractional, Doc: "stock amounts may have decimals"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: banexg.ParamTimeInForce, Doc: "DAY, GTC, IOC, FOK, GTD"},
						{Key: banexg.ParamSession, Doc: "ext or all: stocks fill in pre/post market"},
						{Key: banexg.ParamTrailingStep, Doc: "trailing stops need trailingDistance and trailingStep"},
						{Key: ParamManualOrder, Doc: "ManualOrder flag, default false"},
						{Key: ParamRequestID, Doc: "x-request-id, lets identical orders pass the 15s duplicate guard"},
						{Key: ParamAccountKey, Doc: "account key of this call"},
					},
					banexg.ApiFetchOHLCV: {
						{Key: banexg.ParamPriceType, Doc: "forex: mid (default), bid, ask"},
						{Key: banexg.ParamSession, Doc: "ext or all adds pre/post market samples"},
					},
				},
			},
		},
	}
	exg.Split, exg.Auth = split, auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.WsRefreshURL, exg.WsDecode = exg.dialURL, exg.decodeFrame
	exg.OnWsMsg = func(*banexg.WsClient, *banexg.WsMsg) {} // frames are fully handled by WsDecode
	exg.OnWsReCon = exg.onReCon
	exg.WsReplayFn = exg.replayHandles()
	exg.Self = exg
	err := exg.Init()
	exg.MarketsKey = strings.Join(listOption(exg, banexg.OptAssets, defAssets), ",") + "|" + strings.Join(listOption(exg, banexg.OptExchanges, nil), ",") + "|" + strconv.FormatBool(exg.fractional()) + "|" + exg.accountScope()
	return exg, err
}

var (
	_ banexg.TradingVenue     = (*Saxo)(nil)
	_ banexg.OrderEditor      = (*Saxo)(nil)
	_ banexg.PositionFetcher  = (*Saxo)(nil)
	_ banexg.OrderBookWatcher = (*Saxo)(nil)
	_ banexg.MyTradeWatcher   = (*Saxo)(nil)
	_ banexg.BalanceWatcher   = (*Saxo)(nil)
	_ banexg.CalendarProvider = (*Saxo)(nil)
)

// accountScope is the explicitly chosen account (Credential.UID): tradability (details TradableOn)
// and fractional trading are per account, so the cached catalog is not shared between accounts. Without one the
// default account of the token is used and the catalog is shared by all tokens.
func (e *Saxo) accountScope() string {
	if acc, ok := e.Accounts[e.DefAccName]; ok && acc.Creds != nil && acc.Creds.UID != "" {
		return acc.Creds.UID
	}
	return ""
}
