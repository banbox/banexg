package backpack

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func pub(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: 1}
}

// priv declares a signed endpoint; instruction is the first part of the signing string.
func priv(method, path, instruction string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 1, Auth: true,
		More: map[string]interface{}{moreInstruction: instruction}}
}

func New(options map[string]interface{}) (*Backpack, *errs.Error) {
	orderDocs := []banexg.ParamDoc{
		{Key: banexg.ParamClientOrderId, Doc: "decimal uint32"},
		{Key: banexg.ParamTriggerBy, Doc: "last, mark or index"},
		{Key: banexg.ParamSelfTradePrevention, Doc: "venue native self trade prevention mode"},
	}
	for _, k := range orderPassKeys {
		orderDocs = append(orderDocs, banexg.ParamDoc{Key: k, Doc: "Backpack order field sent as is"})
	}
	exg := &Backpack{
		books: make(map[string]*bookState),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "backpack",
				Name:      "Backpack",
				Countries: []string{"KY"},
			},
			// 1000 request weight per minute per account, 2000 requests per minute per IP.
			RateLimit:  60,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostRest: "https://api.backpack.exchange", HostWs: "wss://ws.backpack.exchange/"},
				Www:  "https://backpack.exchange",
				Doc:  []string{"https://docs.backpack.exchange"},
				Fees: "https://support.backpack.exchange/exchange/trading/fees",
			},
			// Base tier; the account's real rates are returned by GET /api/v1/account (spotMakerFee ... in bps).
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "get", Taker: 0.001, Maker: 0.0008, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetMarkets:       pub("api/v1/markets"),
				MethodGetTickers:       pub("api/v1/tickers"),
				MethodGetTicker:        pub("api/v1/ticker"),
				MethodGetDepth:         pub("api/v1/depth"),
				MethodGetMarkPrices:    pub("api/v1/markPrices"),
				MethodGetKlines:        pub("api/v1/klines"),
				MethodGetFundingRates:  pub("api/v1/fundingRates"),
				MethodGetBorrowMarkets: pub("api/v1/borrowLend/markets"),

				MethodGetCapital:        priv("GET", "api/v1/capital", "balanceQuery"),
				MethodGetCollateral:     priv("GET", "api/v1/capital/collateral", "collateralQuery"),
				MethodGetAccount:        priv("GET", "api/v1/account", "accountQuery"),
				MethodGetBorrowPosition: priv("GET", "api/v1/borrowLend/positions", "borrowLendPositionQuery"),
				MethodGetPositions:      priv("GET", "api/v1/position", "positionQuery"),
				MethodGetOrder:          priv("GET", "api/v1/order", "orderQuery"),
				MethodPostOrder:         priv("POST", "api/v1/order", "orderExecute"),
				MethodDelOrder:          priv("DELETE", "api/v1/order", "orderCancel"),
				MethodGetOpenOrders:     priv("GET", "api/v1/orders", "orderQueryAll"),
				MethodDelOrders:         priv("DELETE", "api/v1/orders", "orderCancelAll"),
				MethodGetOrderHistory:   priv("GET", "wapi/v1/history/orders", "orderHistoryQueryAll"),
				MethodGetFills:          priv("GET", "wapi/v1/history/fills", "fillHistoryQueryAll"),
				MethodGetFundingHistory: priv("GET", "wapi/v1/history/funding", "fundingHistoryQueryAll"),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {banexg.ApiWatchMarkPrices: banexg.HasFail},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{{Key: banexg.OptRecvWindow, Doc: "X-Window of signed requests in ms, at most 600000, default 5000"}},
				Params:  map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: orderDocs},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.WsSubMsgs = exg.subMsgs
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "api/v1/time", Host: HostRest, Method: "GET", Cost: 1}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

// Backpack has no edit-order endpoint and no per-symbol leverage (account-wide leverageLimit only),
// so the largest bundle is SpotExchange plus positions, income, funding and mark price streams.
var (
	_ banexg.TradingVenue     = (*Backpack)(nil)
	_ banexg.SpotExchange     = (*Backpack)(nil)
	_ banexg.PositionFetcher  = (*Backpack)(nil)
	_ banexg.IncomeFetcher    = (*Backpack)(nil)
	_ banexg.PositionWatcher  = (*Backpack)(nil)
	_ banexg.FundingFetcher   = (*Backpack)(nil)
	_ banexg.MarkPriceWatcher = (*Backpack)(nil)
	_ banexg.MyTradesFetcher  = (*Backpack)(nil)
)
