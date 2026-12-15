package tqsdk

import (
	"net/http"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/exchanges/china"
	"github.com/banbox/banexg/utils"
)

// Stream urls are stable pseudo urls; the real endpoint is resolved at every (re)dial (see conn.go).
const (
	urlMd = "tqsdk://md"
	urlTd = "tqsdk://td"
)

func hosts() map[string]string {
	return map[string]string{
		HostAuth:    "https://auth.shinnytech.com",
		HostNs:      "https://api.shinnytech.com",
		HostSymbols: "https://openmd.shinnytech.com",
		HostFiles:   "https://files.shinnytech.com",
		HostMd:      "",
	}
}

func api(host, method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: 1}
}

// TqSdk is the Tianqin (天勤) adapter: market data and trading of China futures over the DIFF protocol.
// Contract rules (multiplier, fees, limits, sessions) come from the china package.
type TqSdk struct {
	*banexg.Exchange
	rules *china.China // rule engine for symbol parsing and fee calculation

	authLock sync.Mutex
	tokens   map[string]*token

	sessLock sync.Mutex
	sessions map[string]*session

	listLock  sync.Mutex
	contracts map[string]*contract // tianqin instrument id -> raw listing (futures, options, KQ continuous)
	holidays  holidayCal
	orderSeq  int64
}

func New(options map[string]interface{}) (*TqSdk, *errs.Error) {
	opts := utils.SafeParams(options)
	if _, ok := opts[banexg.OptMarketType]; !ok {
		opts[banexg.OptMarketType] = banexg.MarketLinear
	}
	if _, ok := opts[banexg.OptCareMarkets]; !ok {
		opts[banexg.OptCareMarkets] = []string{banexg.MarketLinear}
	}
	rules, err := china.New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		return nil, err
	}
	exg := &TqSdk{
		rules:    rules,
		tokens:   map[string]*token{},
		sessions: map[string]*session{},
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "tqsdk",
				Name:      "TqSdk",
				Countries: []string{"CN"},
				FixedLvg:  true,
			},
			RateLimit: 100,
			Options:   opts,
			Hosts: &banexg.ExgHosts{
				Prod:     hosts(),
				Test:     hosts(), // Env "test" selects the simulated trading account, not other hosts
				TestKind: banexg.TestKindAccount,
				Www:      "https://www.shinnytech.com",
				Doc:      []string{"https://doc.shinnytech.com/diff/latest/", "https://doc.shinnytech.com/tqsdk/latest/"},
			},
			Fees: &banexg.ExgFee{Linear: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodToken:      {Path: "auth/realms/shinnytech/protocol/openid-connect/token", Host: HostAuth, Method: "POST", Cost: 1},
				MethodAddAccount: {Path: "auth/realms/shinnytech/rest/update-grant-accounts/{account_id}", Host: HostAuth, Method: "PUT", Cost: 1},
				MethodNs:         api(HostNs, "GET", "ns"),
				MethodSymbols:    api(HostSymbols, "GET", "t/md/symbols/latest.json"),
				MethodHolidays:   api(HostFiles, "GET", "shinny_chinese_holiday.json"),
				MethodBroker:     api(HostFiles, "GET", "{broker}.json"),
			},
			// ApiKey / Secret: the Shinny (快期) user name and password. UID / Password: the futures account at the broker,
			// not needed for the simulated account.
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: DataBrokerID, Doc: "futures broker id (account Creds key or option); " + BrokerSim + " or Env=test: simulated"},
					{Key: DataAppID, Doc: "CTP penetration supervision app id (account Creds key)"},
					{Key: DataSystemInfo, Doc: "CTP penetration supervision system info (account Creds key)"},
					{Key: banexg.OptUID, Doc: "futures account at the broker (with Password)"},
					{Key: OptWithExpired, Doc: "bool: LoadMarkets keeps expired contracts"},
				},
				Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
					{Key: banexg.ParamOffset, Doc: "open (default), close, close_today (SHFE/INE only), close_yesterday"},
					{Key: ParamOrderPriceType, Doc: "CFFEX only: BEST or FIVELEVEL"},
				}},
			},
		},
	}
	exg.Sign = makeSign()
	exg.FetchMarkets = exg.fetchMarkets
	exg.CalcFee = rules.CalcFee // china fee rules; amounts are lots in both
	exg.WsPing = &banexg.WsPing{Every: pingEvery}
	exg.WsDial = exg.GorillaDial(exg.connOpts())
	exg.WsDecode = decodeRaw
	exg.WsMaxConns = 1
	exg.OnWsMsg = exg.handleWsMsg
	exg.OnWsReCon = func(*banexg.WsClient, int) *errs.Error { return nil } // the conn replays its requests itself
	exg.WsReplayFn = exg.replayHandles()
	exg.Self = exg
	if err = exg.Init(); err != nil {
		return nil, err
	}
	exg.MapApiError = mapApiError
	if utils.GetMapVal(exg.Options, OptWithExpired, false) {
		exg.MarketsKey = "withExpired" // the catalog also lists expired contracts
	}
	return exg, nil
}

// makeSign builds plain requests: GET params go to the query, other methods send a urlencoded form.
// The param "_token" becomes the Bearer authorization.
func makeSign() banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		tok := utils.PopMapVal(params, paramToken, "")
		reqUrl, err := utils.FillPath(api.Url, params)
		if err != nil {
			return &banexg.HttpReq{Error: err}
		}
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
		} else if len(params) > 0 {
			body = utils.EncodeQuery(params)
			headers.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return &banexg.HttpReq{Url: reqUrl, Method: api.Method, Headers: headers, Body: body}
	}
}

const paramToken = "_token"

var (
	_ banexg.TradingVenue         = (*TqSdk)(nil)
	_ banexg.OrderBookWatcher     = (*TqSdk)(nil)
	_ banexg.OHLCVWatcher         = (*TqSdk)(nil)
	_ banexg.MyTradeWatcher       = (*TqSdk)(nil)
	_ banexg.BalanceWatcher       = (*TqSdk)(nil)
	_ banexg.PositionFetcher      = (*TqSdk)(nil)
	_ banexg.PositionWatcher      = (*TqSdk)(nil)
	_ banexg.ContractChainFetcher = (*TqSdk)(nil)
	_ banexg.CalendarProvider     = (*TqSdk)(nil)
)
