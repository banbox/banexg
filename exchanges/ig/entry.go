package ig

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// IG limits (live): 30 non-trading and 100 trading requests per minute per account; the demo allows fewer.
// RateLimit is the ms charged per cost unit: 20 units = 2s (30/min), 6 units = 0.6s (100/min).
const (
	costRead  = 20
	costTrade = 6
)

func hosts(rest string) map[string]string { return map[string]string{HostRest: rest} }

// api declares an endpoint. ver is the IG API version sent in the Version header. Every non-GET is a trading
// request unless it is marked session (below).
func api(method, path, ver string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: cost, Auth: true,
		More: map[string]interface{}{"ver": ver}}
}

// sessionApi marks a login management request: it does not trade (and noToken ones carry no session tokens).
func sessionApi(e *banexg.Entry, noToken bool) *banexg.Entry {
	e.Safe, e.More["noToken"] = true, noToken
	return e
}

// asDelete sends the request as POST with the `_method: DELETE` header, the way IG accepts a DELETE with body.
func asDelete(e *banexg.Entry) *banexg.Entry { e.More["delete"] = true; return e }

func New(options map[string]interface{}) (*IG, *errs.Error) {
	exg := &IG{
		epics:      make(map[string]map[string]int),
		tradeWatch: make(map[string]bool),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:   "ig",
				Name: "IG",
				// Forex trades 24x5; index, commodity and share CFDs have their own hours (not in the API as data).
				NoHoliday: false,
				FullDay:   true,
			},
			RateLimit:  100,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod:     hosts("https://api.ig.com/gateway/deal"),
				Test:     hosts("https://demo-api.ig.com/gateway/deal"),
				Variants: map[string]map[string]string{"demo": hosts("https://demo-api.ig.com/gateway/deal")},
				Www:      "https://www.ig.com",
				Doc:      []string{"https://labs.ig.com/rest-trading-api-guide.html"},
			},
			// Trading cost is the spread; IG charges commission only on share CFDs (not modelled).
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodLogin:     sessionApi(api("POST", "session", "2", costRead), true),
				MethodLoginV3:   sessionApi(api("POST", "session", "3", costRead), true),
				MethodRefresh:   sessionApi(api("POST", "session/refresh-token", "1", costRead), true),
				MethodEncKey:    sessionApi(api("GET", "session/encryptionKey", "1", costRead), true),
				MethodSwitchAcc: sessionApi(api("PUT", "session", "1", costRead), false),
				MethodAccounts:  api("GET", "accounts", "1", costRead),
				MethodMarkets:   api("GET", "markets", "2", costRead),
				MethodSearch:    api("GET", "markets", "1", costRead),
				MethodNav:       api("GET", "marketnavigation/{nodeId}", "1", costRead),
				MethodPrices:    api("GET", "prices/{epic}", "3", costRead),
				MethodPositions: api("GET", "positions", "2", costRead),
				MethodOpenPos:   api("POST", "positions/otc", "2", costTrade),
				MethodClosePos:  asDelete(api("POST", "positions/otc", "1", costTrade)),
				MethodEditPos:   api("PUT", "positions/otc/{dealId}", "2", costTrade),
				MethodWorking:   api("GET", "workingorders", "2", costRead),
				MethodOpenWork:  api("POST", "workingorders/otc", "2", costTrade),
				MethodEditWork:  api("PUT", "workingorders/otc/{dealId}", "2", costTrade),
				MethodDelWork:   api("DELETE", "workingorders/otc/{dealId}", "2", costTrade),
				MethodConfirms:  api("GET", "confirms/{dealReference}", "1", costRead),
			},
			// ApiKey is the IG API key and Password the login password; the login identifier is OptUsername and UID the
			// account id to trade (default: the login default account).
			CredKeys: map[string]bool{"ApiKey": true, "Password": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: OptUsername, Doc: "login identifier (account Creds key or option); required"},
					{Key: banexg.OptUID, Doc: "IG account id to trade, default the login default account"},
					{Key: OptEncrypt, Doc: "bool: send the password RSA encrypted (required in some regions)"},
					{Key: OptOAuth, Doc: "bool: log in with POST /session v3 (OAuth) instead of v2 (CST tokens)"},
					{Key: OptEpics, Doc: "epics to load as markets"},
					{Key: OptSearchTerms, Doc: "market search terms whose results are loaded"},
					{Key: OptNavNodes, Doc: "market navigation node ids whose subtree is loaded"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: ParamForceOpen, Doc: "true opens a new deal against an opposite one (hedge), false nets"},
						{Key: ParamGuaranteedStop, Doc: "guaranteed stop (needs stopLossPrice or stopLossDistance)"},
						{Key: banexg.ParamPositionId, Doc: "dealId closed by a reduceOnly market order"},
						{Key: banexg.ParamTrailing, Doc: "market orders: trailing stop, with trailingStep and stopLossDistance"},
					},
					banexg.ApiFetchOHLCV: {{Key: banexg.ParamPriceType, Doc: "mid (default), bid, ask or last"}},
				},
			},
		},
	}
	exg.Auth = exg.auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.WsDial, exg.WsDecode, exg.WsMaxConns = exg.dialStream, decodeStream, 1
	exg.OnWsMsg = exg.handleWsMsg
	exg.OnWsReCon = func(*banexg.WsClient, int) *errs.Error { return nil } // the conn re-subscribes itself
	exg.WsReplayFn = exg.replayHandles()
	exg.Self = exg
	err := exg.Init()
	exg.MarketsKey = exg.catalogKey()
	return exg, err
}

// BuildClientOrderID makes the IG dealReference of an order (22 alphanumeric chars, IG allows 30).
func (e *IG) BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("", namespace, orderID, randomize)
}

var (
	_ banexg.TradingVenue          = (*IG)(nil)
	_ banexg.OrderEditor           = (*IG)(nil)
	_ banexg.PositionFetcher       = (*IG)(nil)
	_ banexg.OrderBookWatcher      = (*IG)(nil)
	_ banexg.MyTradeWatcher        = (*IG)(nil)
	_ banexg.ClientOrderCapability = (*IG)(nil)
)
