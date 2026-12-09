package webull

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// api declares an endpoint; cost scales the minimum gap between requests (RateLimit ms * cost). Every POST is
// Risky except the bar query.
func api(method, path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostApi, Method: method, Cost: cost, Auth: true}
}

func New(options map[string]interface{}) (*Webull, *errs.Error) {
	exg := &Webull{
		accIDs: make(map[string]string),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "webull",
				Name:      "Webull",
				Countries: []string{"US", "HK"},
			},
			// Production limits: market data 300/60s, account/order queries 2/2s, account list 10/30s, orders 600/60s.
			RateLimit: 100,
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostApi: "https://api.webull.com"},
				Test: map[string]string{HostApi: "https://api.sandbox.webull.com"},
				Variants: map[string]map[string]string{
					SiteHK:           {HostApi: "https://api.webull.hk"},
					SiteHK + "-test": {HostApi: "https://api.sandbox.webull.hk"},
					SiteJP:           {HostApi: "https://api.webull.co.jp"},
					SiteSG:           {HostApi: "https://api.webull.com.sg"},
					SiteTH:           {HostApi: "https://api.webull.co.th"},
					SiteAU:           {HostApi: "https://api.webull.com.au"},
					SiteMY:           {HostApi: "https://api.webull.com.my"},
					SiteUK:           {HostApi: "https://api.webull-uk.com"},
					SiteEU:           {HostApi: "https://api.webull.eu"},
				},
				Www:  "https://www.webull.com",
				Doc:  []string{"https://developer.webull.com/apis/docs", "https://developer.webull.hk/apis/docs"},
				Fees: "https://www.webull.com/pricing",
			},
			// Trading fees equal those of the Webull app; they are not modelled.
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodGetAccounts:    api("GET", "trading/accounts/list", 30),
				MethodGetBalance:     api("GET", "trading/assets/balances/get", 10),
				MethodGetPositions:   api("GET", "trading/assets/positions/list", 10),
				MethodGetInstruments: api("GET", "trading/instruments/stocks/profiles/list", 10),
				MethodPostOrder:      api("POST", "trading/orders/place", 1),
				MethodReplaceOrder:   api("POST", "trading/orders/replace", 1),
				MethodCancelOrder:    api("POST", "trading/orders/cancel", 1),
				MethodGetOrder:       api("GET", "trading/orders/get", 10),
				MethodGetOpenOrders:  api("GET", "trading/orders/open-orders/list", 10),
				MethodGetOrderHist:   api("GET", "trading/orders/historical-orders/list", 10),
				MethodGetSnapshots:   api("GET", "market-data/stocks/snapshots/list", 2),
				MethodGetDepth:       api("GET", "market-data/stocks/depths/list", 2),
				MethodPostBars:       {Path: "market-data/stocks/bars/list", Host: HostApi, Method: "POST", Cost: 2, Auth: true, Safe: true},
			},
			// ApiKey/Secret: app key and secret; Token: 2FA access token (x-access-token), optional;
			// UID: account_id, optional (default: the first cash/margin account).
			CredKeys:   map[string]bool{"ApiKey": true, "Secret": true},
			TimeFrames: timeframes,
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptUID, Doc: "account_id; default the first cash/margin account"},
					{Key: banexg.OptToken, Doc: "2FA access token"},
					{Key: banexg.OptExchanges, Doc: "MICs whose markets are listed (US MICs, XHKG, XSHG/XSHE); default by site"},
					{Key: banexg.OptAssets, Doc: "stock (default) and/or etf categories to list"},
					{Key: banexg.OptSymbols, Doc: "list these symbols only"},
					{Key: banexg.OptSite, Doc: "hk, jp, sg, th, au, my, uk, eu; empty is the US deployment"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: ParamAccountID, Doc: "account_id of this call"},
						{Key: banexg.ParamTimeInForce, Doc: "DAY (default), GTC, GTD"},
						{Key: banexg.ParamSession, Doc: "US stocks only: ext, night, all"},
						{Key: "no_party_ids", Doc: "other keys are sent as order fields (HK BCAN, account_tax_type...)"},
					},
					banexg.ApiFetchOHLCV: {{Key: banexg.ParamSession, Doc: "US only: pre, regular (default), post, night, ext, all"}},
				},
			},
		},
	}
	exg.Split, exg.Auth = split, auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.Self = exg
	if err := exg.Init(); err != nil {
		return exg, err
	}
	cats, err := exg.categories()
	exg.MarketsKey = strings.Join(cats, ",") // the catalog of the listed categories
	return exg, err
}

var (
	_ banexg.TradingVenue          = (*Webull)(nil)
	_ banexg.OrderEditor           = (*Webull)(nil)
	_ banexg.PositionFetcher       = (*Webull)(nil)
	_ banexg.PriceSymbolCapability = (*Webull)(nil)
)
