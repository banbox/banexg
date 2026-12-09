package zerodha

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// api declares a REST endpoint; cost scales the minimum gap between requests (RateLimit ms * cost). Authenticated
// writes are Risky.
func api(method, path string, cost float64, auth bool) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: cost, Auth: auth}
}

func New(options map[string]interface{}) (*Zerodha, *errs.Error) {
	exg := &Zerodha{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "zerodha",
				Name:      "Zerodha Kite Connect",
				Countries: []string{"IN"},
			},
			// 10 requests per second; the quote API allows 1 and the historical API 3 per second. Orders are further
			// capped at 400 per minute and 5000 per day.
			RateLimit:  100,
			WsMaxConns: 1, // order postbacks reach every connection: one connection avoids duplicate fills
			Options:    options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostRest: "https://api.kite.trade",
					HostWs:   "wss://ws.kite.trade",
					HostWww:  "https://kite.zerodha.com",
				},
				Www:  "https://kite.trade",
				Doc:  []string{"https://kite.trade/docs/connect/v3/", "https://github.com/zerodha/gokiteconnect", "https://github.com/zerodha/pykiteconnect"},
				Fees: "https://zerodha.com/charges",
			},
			// Brokerage and statutory charges depend on the segment and the plan; not modelled.
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodSession:     api("POST", "session/token", 1, false),
				MethodInstruments: {Path: "instruments/{exchange}", Host: HostRest, Method: "GET", Cost: 1, More: map[string]interface{}{"csv": true}},
				MethodQuote:       api("GET", "quote", 10, true),
				MethodHistorical:  api("GET", "instruments/historical/{token}/{interval}", 3.4, true),
				MethodMargins:     api("GET", "user/margins", 1, true),
				MethodPositions:   api("GET", "portfolio/positions", 1, true),
				MethodHoldings:    api("GET", "portfolio/holdings", 1, true),
				MethodOrders:      api("GET", "orders", 1, true),
				MethodOrderHist:   api("GET", "orders/{order_id}", 1, true),
				MethodPlaceOrder:  api("POST", "orders/{variety}", 1, true),
				MethodModifyOrder: api("PUT", "orders/{variety}/{order_id}", 1, true),
				MethodCancelOrder: api("DELETE", "orders/{variety}/{order_id}", 1, true),
			},
			// ApiKey: Kite api_key; Secret: api_secret, only needed by GenerateSession; Token: the access token of
			// the day (obtained by the login flow), may also be set with SetAccessToken.
			CredKeys:   map[string]bool{"ApiKey": true},
			TimeFrames: timeFrames,
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptApiSecret, Doc: "api_secret, only needed by GenerateSession"},
					{Key: banexg.OptToken, Doc: "access token of the day; SetAccessToken / GenerateSession override it"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: banexg.ParamTimeInForce, Doc: "DAY (default), IOC, TTL"},
						{Key: banexg.ParamClientOrderId, Doc: "sent as tag: 1-20 alphanumeric characters"},
						{Key: banexg.ParamSlippage, Doc: "market protection of market and stop_market orders; default automatic"},
						{Key: ParamMarketProtection, Doc: "native market protection: -1 automatic, 0 none, 1-100 percent"},
						{Key: ParamProduct, Doc: "CNC, MIS, NRML, MTF"},
						{Key: ParamVariety, Doc: "regular, amo, co, iceberg, auction"},
						{Key: ParamValidityTTL, Doc: "minutes of timeInForce TTL"},
						{Key: ParamDisclosedQty, Doc: "disclosed quantity in shares"},
						{Key: ParamIcebergLegs, Doc: "2-50 legs"},
						{Key: ParamIcebergQty, Doc: "quantity per leg"},
						{Key: ParamAuctionNumber, Doc: "auction variety"},
						{Key: ParamAutoSlice, Doc: "split orders above the freeze quantity"},
					},
					banexg.ApiCancelOrder:    {{Key: ParamParentOrderID, Doc: "second leg of a cover order"}, {Key: ParamVariety, Doc: "order variety"}},
					banexg.ApiFetchPositions: {{Key: ParamHoldings, Doc: "return the demat holdings"}},
				},
			},
		},
	}
	exg.Split, exg.Auth, exg.Unwrap = split, makeAuth(exg), unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.WsDecode = decodeFrame(exg)
	exg.WsRefreshURL = exg.dialURL
	exg.CheckWsTimeout = makeCheckWsTimeout(exg)
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.TradingVenue     = (*Zerodha)(nil)
	_ banexg.OrderEditor      = (*Zerodha)(nil)
	_ banexg.PositionFetcher  = (*Zerodha)(nil)
	_ banexg.OrderBookWatcher = (*Zerodha)(nil)
	_ banexg.MyTradeWatcher   = (*Zerodha)(nil)
)
