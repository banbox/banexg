package kis

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const quotePath = "uapi/domestic-stock/v1/quotations/"
const tradePath = "uapi/domestic-stock/v1/trading/"

// api declares an authenticated REST endpoint (Bearer token, app key and secret headers); the POSTs are Risky.
func api(method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 1, Auth: true}
}

// oauth declares a token endpoint: the app key pair travels in the body.
func oauth(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "POST", Cost: 1}
}

func New(options map[string]interface{}) (*Kis, *errs.Error) {
	// 18 requests per second per app key on production, 1 per second on VTS paper trading.
	rateLimit := int64(60)
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		rateLimit = 1100
	}
	exg := &Kis{
		wsKeys: map[string]wsCipher{},
		fills:  map[string]float64{},
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "kis",
				Name:      "Korea Investment & Securities",
				Countries: []string{"KR"},
			},
			RateLimit:  rateLimit,
			WsMaxConns: 1, // one websocket session per app key
			Options:    options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostRest:   "https://openapi.koreainvestment.com:9443",
					HostWs:     "ws://ops.koreainvestment.com:21000/tryitout",
					HostMaster: defMasterURL,
				},
				// VTS paper trading uses its own app key pair and account.
				Test: map[string]string{
					HostRest:   "https://openapivts.koreainvestment.com:29443",
					HostWs:     "ws://ops.koreainvestment.com:31000/tryitout",
					HostMaster: defMasterURL,
				},
				Www:  "https://apiportal.koreainvestment.com",
				Doc:  []string{"https://apiportal.koreainvestment.com/apiservice", "https://github.com/koreainvestment/open-trading-api"},
				Fees: "https://www.truefriend.com/main/customer/guide/Guide.jsp?&cmd=TF04ag010002",
			},
			// Commission is set per account by the broker and the sell side tax changes by year; not modelled.
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodToken:        oauth("oauth2/tokenP"),
				MethodApproval:     oauth("oauth2/Approval"),
				MethodPrice:        api("GET", quotePath+"inquire-price"),
				MethodAskingPrice:  api("GET", quotePath+"inquire-asking-price-exp-ccn"),
				MethodDailyChart:   api("GET", quotePath+"inquire-daily-itemchartprice"),
				MethodMinuteChart:  api("GET", quotePath+"inquire-time-dailychartprice"),
				MethodHoliday:      api("GET", quotePath+"chk-holiday"),
				MethodBalance:      api("GET", tradePath+"inquire-balance"),
				MethodOrder:        api("POST", tradePath+"order-cash"),
				MethodOrderRvseCnl: api("POST", tradePath+"order-rvsecncl"),
				MethodDailyCcld:    api("GET", tradePath+"inquire-daily-ccld"),
			},
			// ApiKey/Secret: app key and secret of the environment; UID: account "12345678-01" (8 digit account and
			// 2 digit product code).
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptUID, Doc: "account number like 12345678-01"},
					{Key: OptHtsID, Doc: "HTS id of the order notice stream (WatchMyTrades); per account a key of its credentials"},
					{Key: OptExchange, Doc: "default venue of quotes and orders: KRX (default), NXT, SOR"},
					{Key: banexg.OptSymbols, Doc: "symbols LoadMarkets seeds instead of downloading the master files"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: ParamExchange, Doc: "KRX, NXT, SOR"},
						{Key: banexg.ParamTimeInForce, Doc: "DAY (default), IOC, FOK"},
						{Key: banexg.ParamTriggerPrice, Doc: "condition price (CNDT_PRIC)"},
						{Key: ParamOrdDvsn, Doc: "raw ORD_DVSN code"},
						{Key: ParamSellType, Doc: "SLL_TYPE of sells: 01 (default), 02, 05"},
					},
				},
			},
		},
	}
	exg.Split, exg.Auth = split, makeAuth(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = exg.subMsgs
	exg.WsDecode = exg.decodeFrame
	exg.Self = exg
	err := exg.Init()
	exg.MarketsKey = exg.GetHost(HostMaster) // the catalog is read from this master file location
	return exg, err
}

var (
	_ banexg.TradingVenue     = (*Kis)(nil)
	_ banexg.OrderEditor      = (*Kis)(nil)
	_ banexg.PositionFetcher  = (*Kis)(nil)
	_ banexg.OrderBookWatcher = (*Kis)(nil)
	_ banexg.TradeWatcher     = (*Kis)(nil)
	_ banexg.MyTradeWatcher   = (*Kis)(nil)
	_ banexg.CalendarProvider = (*Kis)(nil)
)
