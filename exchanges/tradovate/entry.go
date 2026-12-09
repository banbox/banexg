package tradovate

import (
	"net/http"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// api declares a REST endpoint. cost is the rate limiter weight (RateLimit ms per unit). noAuth endpoints are
// called without an access token.
func api(method, path string, risky, noAuth bool) *banexg.Entry {
	e := &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 1, Risky: risky}
	if noAuth {
		e.More = map[string]interface{}{"noAuth": true}
	}
	return e
}

func hosts(rest, ws string) map[string]string {
	return map[string]string{HostRest: rest, HostWs: ws, HostMd: "wss://md.tradovateapi.com/v1/websocket"}
}

func New(options map[string]interface{}) (*Tradovate, *errs.Error) {
	opts := utils.SafeParams(options)
	if _, ok := opts[banexg.OptMarketType]; !ok {
		opts[banexg.OptMarketType] = banexg.MarketLinear
	}
	if _, ok := opts[banexg.OptCareMarkets]; !ok {
		opts[banexg.OptCareMarkets] = []string{banexg.MarketLinear}
	}
	exg := &Tradovate{
		accts: map[string]*acct{},
		curs:  map[int64]string{},
		tm:    defTiming,
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "tradovate",
				Name:      "Tradovate",
				Countries: []string{"US"},
				// CME Globex trades Sunday to Friday with a daily one hour break and holiday closures.
				NoHoliday: false,
				FullDay:   false,
			},
			RateLimit: 20, // the user level limit is far above this; endpoint penalties are handled on response
			Options:   opts,
			Hosts: &banexg.ExgHosts{
				Prod: hosts("https://live.tradovateapi.com/v1", "wss://live.tradovateapi.com/v1/websocket"),
				Test: hosts("https://demo.tradovateapi.com/v1", "wss://demo.tradovateapi.com/v1/websocket"),
				Www:  "https://www.tradovate.com",
				Doc:  []string{"https://partner.ninjatrader.com/connect/overview/core-concepts/architecture-overview", "https://api.tradovate.com/"},
			},
			// Commissions are per contract and depend on the plan: no percentage fee is modelled.
			Fees: &banexg.ExgFee{Linear: &banexg.TradeFee{FeeSide: "quote"}},
			Apis: map[string]*banexg.Entry{
				MethodAuth:          api("POST", "auth/accesstokenrequest", false, true),
				MethodRenew:         api("GET", "auth/renewaccesstoken", false, false),
				MethodAccountList:   api("GET", "account/list", false, false),
				MethodProductList:   api("GET", "product/list", false, false),
				MethodExchangeList:  api("GET", "exchange/list", false, false),
				MethodCurrencyList:  api("GET", "currency/list", false, false),
				MethodMaturityLDeps: api("GET", "contractMaturity/ldeps", false, false),
				MethodContractLDeps: api("GET", "contract/ldeps", false, false),
				MethodPlaceOrder:    api("POST", "order/placeorder", true, false),
				MethodCancelOrder:   api("POST", "order/cancelorder", true, false),
				MethodModifyOrder:   api("POST", "order/modifyorder", true, false),
				MethodOrderItem:     api("GET", "order/item", false, false),
				MethodOrderLDeps:    api("GET", "order/ldeps", false, false),
				MethodVersionLDeps:  api("GET", "orderVersion/ldeps", false, false),
				MethodFillLDeps:     api("GET", "fill/ldeps", false, false),
				MethodPositionLDeps: api("GET", "position/ldeps", false, false),
				MethodCashSnapshot:  api("POST", "cashBalance/getcashbalancesnapshot", false, false),
				MethodCashLDeps:     api("GET", "cashBalance/ldeps", false, false),
			},
			TimeFrames: timeFrames,
			// ApiKey: user name, Password: password, Secret: API key secret (sec), UID: trading account name or id.
			// The secret and client id are optional: the access token request only requires name and password.
			CredKeys: map[string]bool{"ApiKey": true, "Password": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: OptCid, Doc: "API key client id (account Creds key or option)"},
					{Key: banexg.OptUID, Doc: "trading account name or id when the user owns several"},
					{Key: banexg.OptProducts, Doc: "product codes to list, default all"},
					{Key: OptAppID, Doc: "registered application name, default banexg"},
					{Key: OptAppVersion, Doc: "application version, default 1.0"},
					{Key: OptDeviceID, Doc: "stable device id, default derived from the user name"},
				},
				Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
					{Key: ParamIsAutomated, Doc: "bool, default true: placed by software (CME rule 536-B)"},
					{Key: ParamOperatorID, Doc: "operator id, only with a NinjaTrader allow-list"},
					{Key: banexg.ParamComment, Doc: "order text"},
				}},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = exg.fetchMarkets
	exg.MapApiError = mapApiError
	exg.MapBodyError = mapBodyError
	exg.WsReplayFn = exg.replayHandles()
	exg.Self = exg
	if err := exg.Init(); err != nil {
		return nil, err
	}
	return exg, nil
}

// makeSign builds REST requests: GET params go to the query, other methods send a JSON body. The param
// paramToken becomes the Bearer authorization.
func makeSign(e *Tradovate) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accName := e.PopAccName(params)
		if err := e.CheckRiskyAllowed(api, accName); err != nil {
			return &banexg.HttpReq{Error: err, Private: true}
		}
		tok := utils.PopMapVal(params, paramToken, "")
		reqUrl := api.Url
		headers := http.Header{}
		headers.Set("Accept", "application/json")
		if tok != "" {
			headers.Set("Authorization", "Bearer "+tok)
		}
		body := ""
		if api.Method == "GET" {
			if q := utils.EncodeQuery(params); q != "" {
				reqUrl += "?" + q
			}
		} else {
			body, _ = utils.MarshalString(params)
			headers.Set("Content-Type", "application/json")
		}
		return &banexg.HttpReq{AccName: accName, Url: reqUrl, Method: api.Method, Headers: headers, Body: body, Private: tok != ""}
	}
}

var (
	_ banexg.TradingVenue         = (*Tradovate)(nil)
	_ banexg.OrderEditor          = (*Tradovate)(nil)
	_ banexg.PositionFetcher      = (*Tradovate)(nil)
	_ banexg.OrderBookWatcher     = (*Tradovate)(nil)
	_ banexg.OHLCVWatcher         = (*Tradovate)(nil)
	_ banexg.MyTradeWatcher       = (*Tradovate)(nil)
	_ banexg.BalanceWatcher       = (*Tradovate)(nil)
	_ banexg.PositionWatcher      = (*Tradovate)(nil)
	_ banexg.MyTradesFetcher      = (*Tradovate)(nil)
	_ banexg.ContractChainFetcher = (*Tradovate)(nil)
)

var _ banexg.AccountAccessFetcher = (*Tradovate)(nil)
