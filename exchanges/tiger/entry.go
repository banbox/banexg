package tiger

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// api declares a method on the shared gateway. cost scales the minimum gap between requests: the limits are
// 120/min (high), 60/min (mid) and 10/min (low) per tiger id and method (docs.itigerup.com/docs/ratelimit).
func api(wire string, cost float64, risky bool) *banexg.Entry {
	return &banexg.Entry{Path: "gateway", Host: HostApi, Method: "POST", Cost: cost, Risky: risky,
		More: map[string]interface{}{"method": wire}}
}

const (
	costHigh = 1
	costMid  = 2
	costLow  = 12
)

func New(options map[string]interface{}) (*Tiger, *errs.Error) {
	exg := &Tiger{
		accIDs:   make(map[string]string),
		accTypes: make(map[string]string),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "tiger",
				Name:      "Tiger Brokers",
				Countries: []string{"SG", "US", "HK", "AU", "NZ"},
			},
			RateLimit: 500, // 120 requests per minute for the high frequency methods
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostApi: "https://openapi.tigerfintech.com"},
				Variants: map[string]map[string]string{
					SiteUS: {HostApi: "https://openapi.tradeup.com"},
				},
				Www:  "https://www.tigerbrokers.com",
				Doc:  []string{"https://docs.itigerup.com/"},
				Fees: "https://www.itigerup.com/commissions",
			},
			// Commissions depend on the account plan; they are not modelled.
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodAccounts:    api(MethodAccounts, costMid, false),
				MethodAssets:      api(MethodAssets, costMid, false),
				MethodPrimeAssets: api(MethodPrimeAssets, costMid, false),
				MethodPositions:   api(MethodPositions, costMid, false),
				MethodOrders:      api(MethodOrders, costHigh, false),
				MethodActiveOrder: api(MethodActiveOrder, costHigh, false),
				MethodOrderNo:     api(MethodOrderNo, costHigh, false),
				MethodPlaceOrder:  api(MethodPlaceOrder, costHigh, true),
				MethodModifyOrder: api(MethodModifyOrder, costHigh, true),
				MethodCancelOrder: api(MethodCancelOrder, costHigh, true),
				MethodContracts:   api(MethodContracts, costMid, false),
				MethodSymbolNames: api(MethodSymbolNames, costLow, false),
				MethodBrief:       api(MethodBrief, costHigh, false),
				MethodKline:       api(MethodKline, costMid, false),
				MethodDepth:       api(MethodDepth, costMid, false),
				MethodCalendar:    api(MethodCalendar, costMid, false),
				MethodCorpAction:  api(MethodCorpAction, costMid, false),
				MethodGrabQuote:   api(MethodGrabQuote, costLow, false),
			},
			// ApiKey: tiger_id; ApiSecret: RSA private key (PEM, bare base64 DER or a file path);
			// UID: account number (optional, default the first account); Token: HK licence token (optional).
			CredKeys:   map[string]bool{"ApiKey": true, "Secret": true},
			TimeFrames: timeframes,
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptUID, Doc: "account number; default the first account of the tiger id"},
					{Key: banexg.OptToken, Doc: "HK licence token"},
					{Key: banexg.OptExchanges, Doc: "MICs whose markets are listed: US (XNYS, XNAS...), XHKG, XSHG/XSHE, XSES; default US"},
					{Key: banexg.OptSymbols, Doc: "load full contract details of these symbols only"},
					{Key: OptDeviceId, Doc: "sent as device_id"},
					{Key: OptGrabQuote, Doc: "claim market data access for this device on the first quote request"},
					{Key: OptLang, Doc: "lang of requests, default en_US"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: ParamAccountID, Doc: "account number of this call"},
						{Key: banexg.ParamTimeInForce, Doc: "DAY (default), GTC, GTD, OPG"},
						{Key: banexg.ParamSession, Doc: "US stocks only: ext, night, all"},
						{Key: "adjust_limit", Doc: "other keys are sent as order fields"},
					},
					banexg.ApiFetchOHLCV:     {{Key: banexg.ParamSession, Doc: "pre, regular, post or night"}},
					banexg.ApiFetchOrderBook: {{Key: banexg.ParamSession, Doc: "pre, regular, post or night"}},
				},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.Self = exg
	if err := exg.Init(); err != nil {
		return exg, err
	}
	mkts, err := exg.markets()
	exg.MarketsKey = strings.Join(mkts, ",") + "|" + exg.GetHost(HostApi) // markets listed, gateway asked
	return exg, err
}

var (
	_ banexg.TradingVenue          = (*Tiger)(nil)
	_ banexg.OrderEditor           = (*Tiger)(nil)
	_ banexg.PositionFetcher       = (*Tiger)(nil)
	_ banexg.PriceSymbolCapability = (*Tiger)(nil)
	_ banexg.CalendarProvider      = (*Tiger)(nil)
	_ banexg.CorpActionFetcher     = (*Tiger)(nil)
)
