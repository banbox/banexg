package longbridge

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// priv declares an authenticated REST endpoint; the writes are Risky (never auto-retried).
func priv(method, path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: cost, Auth: true}
}

func New(options map[string]interface{}) (*Longbridge, *errs.Error) {
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "longbridge has no sandbox host: use a paper account's credentials without env=test")
	}
	exg := &Longbridge{
		conns:    map[string]*lbConn{},
		quoteSub: newSubBook(),
		fills:    map[string]float64{},
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "longbridge",
				Name:      "Longbridge",
				Countries: []string{"HK"},
			},
			// Trading API: at most 30 calls per 30s. Cost scales the minimum gap between requests.
			RateLimit: 40,
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostRest:    "https://openapi.longbridge.com",
					HostWsQuote: "wss://openapi-quote.longbridge.com/v2",
					HostWsTrade: "wss://openapi-trade.longbridge.com/v2",
				},
				// There is no sandbox host; paper trading is selected by the account's credentials.
				Test: map[string]string{
					HostRest:    "https://openapi.longbridge.com",
					HostWsQuote: "wss://openapi-quote.longbridge.com/v2",
					HostWsTrade: "wss://openapi-trade.longbridge.com/v2",
				},
				Variants: map[string]map[string]string{
					SiteCN: {
						HostRest:    "https://openapi.longbridge.cn",
						HostWsQuote: "wss://openapi-quote.longbridge.cn/v2",
						HostWsTrade: "wss://openapi-trade.longbridge.cn/v2",
					},
				},
				Www:  "https://longbridge.com",
				Doc:  []string{"https://open.longbridge.com/docs"},
				Fees: "https://longbridge.com/en/pricing",
			},
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodTokenRefresh: priv("GET", "v1/token/refresh", 1),
				MethodOAuthToken:   {Path: "oauth2/token", Host: HostRest, Method: "POST", Cost: 1, More: map[string]interface{}{"form": true}},
				MethodSocketToken:  priv("GET", "v2/socket/token", 1),
				MethodTradeSubmit:  priv("POST", "v1/trade/order", 25),
				MethodTradeReplace: priv("PUT", "v1/trade/order", 25),
				MethodTradeCancel:  priv("DELETE", "v1/trade/order", 25),
				MethodTradeOrder:   priv("GET", "v1/trade/order", 25),
				MethodTradeToday:   priv("GET", "v1/trade/order/today", 25),
				MethodTradeHistory: priv("GET", "v1/trade/order/history", 25),
				MethodExecToday:    priv("GET", "v1/trade/execution/today", 25),
				MethodExecHistory:  priv("GET", "v1/trade/execution/history", 25),
				MethodAssetAccount: priv("GET", "v1/asset/account", 25),
				MethodAssetStock:   priv("GET", "v1/asset/stock", 25),
			},
			// ApiKey: app key (legacy) or OAuth client_id; Token: access token; Secret: app secret (legacy only).
			CredKeys:   map[string]bool{"ApiKey": true, "Token": true},
			TimeFrames: timeFrames,
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptApiSecret, Doc: "app secret of a legacy API key; empty = OAuth (ApiKey is the client_id)"},
					{Key: banexg.OptRefreshToken, Doc: "OAuth refresh token; per account the RefreshToken key of its credentials"},
					{Key: banexg.OptOnToken, Doc: "persist the rotated tokens here"},
					{Key: banexg.OptSymbols, Doc: "symbols LoadMarkets seeds (there is no list-all endpoint)"},
					{Key: banexg.OptSite, Doc: "cn: mainland China access points"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: ParamOrderType, Doc: "native type: LO ELO MO AO ALO ODD SLO LIT MIT TSLPAMT TSLPPCT"},
						{Key: banexg.ParamTimeInForce, Doc: "DAY (default), GTC, GTD"},
						{Key: banexg.ParamSession, Doc: "ext or night"},
						{Key: ParamLimitOffset, Doc: "limit offset of TSLPAMT/TSLPPCT"},
						{Key: ParamMonitorPrice, Doc: "monitor price"},
						{Key: ParamTriggerCount, Doc: "trigger count"},
						{Key: ParamLimitDepthLevel, Doc: "limit depth level"},
					},
				},
			},
		},
	}
	exg.Split, exg.Auth, exg.Unwrap = split, makeAuth(exg), unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var _ banexg.TradingVenue = (*Longbridge)(nil)

var (
	_ banexg.MyTradeWatcher   = (*Longbridge)(nil)
	_ banexg.OrderBookWatcher = (*Longbridge)(nil)
	_ banexg.OrderEditor      = (*Longbridge)(nil)
	_ banexg.PositionFetcher  = (*Longbridge)(nil)
	_ banexg.TradeWatcher     = (*Longbridge)(nil)
)
