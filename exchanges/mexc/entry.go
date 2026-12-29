package mexc

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	spotPre = "api/v3/"
	futPre  = "api/v1/"
)

// pub declares an unsigned GET endpoint; cost approximates the request weight.
func pub(path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: cost}
}

func spotPriv(method, path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: spotPre + path, Host: HostRest, Method: method, Cost: cost, Auth: true}
}

func futPriv(method, path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: futPre + "private/" + path, Host: HostRest, Method: method, Cost: cost, Auth: true}
}

func New(options map[string]interface{}) (*MEXC, *errs.Error) {
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "mexc has no sandbox, only production is available")
	}
	hosts := map[string]string{HostRest: "https://api.mexc.com", HostWsSpot: "wss://wbs-api.mexc.com/ws",
		HostWsFut: "wss://contract.mexc.com/edge"}
	exg := &MEXC{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "mexc",
				Name:      "MEXC",
				Countries: []string{"SC"},
			},
			// IP weight limit is 300 per 10s (30/s); one unit of Entry.Cost spaces requests by RateLimit ms.
			RateLimit:  34,
			Options:    options,
			TimeFrames: spotTimeFrames,
			Hosts: &banexg.ExgHosts{
				Prod: hosts,
				Test: hosts, // no sandbox: New rejects OptEnv=test
				Www:  "https://www.mexc.com",
				Doc: []string{"https://www.mexc.com/api-docs/spot-v3/introduction",
					"https://www.mexc.com/api-docs/futures/update-log"},
				Fees: "https://www.mexc.com/fee",
			},
			Fees: &banexg.ExgFee{
				Main:    &banexg.TradeFee{FeeSide: "get", Taker: 0.0005, Maker: 0, Percentage: true},
				Linear:  &banexg.TradeFee{FeeSide: "quote", Taker: 0.0001, Maker: 0, Percentage: true},
				Inverse: &banexg.TradeFee{FeeSide: "base", Taker: 0.0001, Maker: 0, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodServerTime:        pub(spotPre+"time", 1),
				MethodSpotGetInfo:       pub(spotPre+"exchangeInfo", 25),
				MethodSpotGetTicker24h:  pub(spotPre+"ticker/24hr", 25),
				MethodSpotGetDepth:      pub(spotPre+"depth", 3),
				MethodSpotGetKlines:     pub(spotPre+"klines", 1),
				MethodSpotGetAccount:    spotPriv("GET", "account", 10),
				MethodSpotPostOrder:     spotPriv("POST", "order", 3),
				MethodSpotGetOrder:      spotPriv("GET", "order", 2),
				MethodSpotDelOrder:      spotPriv("DELETE", "order", 3),
				MethodSpotGetOpenOrders: spotPriv("GET", "openOrders", 3),
				MethodSpotGetAllOrders:  spotPriv("GET", "allOrders", 10),
				MethodSpotGetMyTrades:   spotPriv("GET", "myTrades", 10),
				MethodSpotPostListenKey: spotPriv("POST", "userDataStream", 3),
				MethodSpotPutListenKey:  spotPriv("PUT", "userDataStream", 3),
				MethodSpotDelListenKey:  spotPriv("DELETE", "userDataStream", 3),

				MethodFutGetDetail:       pub(futPre+"contract/detail", 10),
				MethodFutGetTicker:       pub(futPre+"contract/ticker", 3),
				MethodFutGetDepth:        pub(futPre+"contract/depth/{symbol}", 4),
				MethodFutGetKline:        pub(futPre+"contract/kline/{symbol}", 3),
				MethodFutGetFairKline:    pub(futPre+"contract/kline/fair_price/{symbol}", 3), // mark price
				MethodFutGetIndexKline:   pub(futPre+"contract/kline/index_price/{symbol}", 3),
				MethodFutGetFunding:      pub(futPre+"contract/funding_rate/{symbol}", 3),
				MethodFutGetFundings:     pub(futPre+"contract/funding_rate", 3),
				MethodFutGetFundingHist:  pub(futPre+"contract/funding_rate/history", 3),
				MethodFutGetAssets:       futPriv("GET", "account/assets", 3),
				MethodFutGetPositions:    futPriv("GET", "position/open_positions", 3),
				MethodFutPostOrder:       futPriv("POST", "order/create", 3),
				MethodFutPostCancel:      futPriv("POST", "order/cancel", 3),
				MethodFutPostCancelExt:   futPriv("POST", "order/cancel_with_external", 3),
				MethodFutPostChangeLimit: futPriv("POST", "order/change_limit_order", 3),
				MethodFutGetOrder:        futPriv("GET", "order/get/{orderId}", 3),
				MethodFutGetOrderExt:     futPriv("GET", "order/external/{symbol}/{external_oid}", 3),
				MethodFutGetOpenOrders:   futPriv("GET", "order/list/open_orders", 3),
				MethodFutGetHistOrders:   futPriv("GET", "order/list/history_orders", 3),
				MethodFutGetDeals:        futPriv("GET", "order/list/order_deals/v3", 3),
				MethodFutPostLeverage:    futPriv("POST", "position/change_leverage", 3),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiWatchPositions:    banexg.HasFail,
					banexg.ApiWatchMarkPrices:   banexg.HasFail,
					banexg.ApiUnWatchMarkPrices: banexg.HasFail,
					banexg.ApiSetLeverage:       banexg.HasFail,
					banexg.ApiEditOrder:         banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{
				banexg.ApiCreateOrder: {
					{Key: banexg.ParamMarginMode, Doc: "futures: cross (default) or isolated"},
					{Key: banexg.ParamLeverage, Doc: "futures order leverage, required for isolated margin"},
					{Key: banexg.ParamCost, Doc: "spot market buy: quote amount to spend (default amount*price)"},
				},
				banexg.ApiSetLeverage: {{Key: banexg.ParamMarginMode, Doc: "margin mode of sides without a position, default cross"}},
				banexg.ApiFetchOrders: {{Key: "states", Doc: "futures order states, default 1,2,3,4,5 (all)"}},
			}},
		},
	}
	exg.wsState = newWsState()
	exg.WsMaxConns = 5 // the docs state no connection limit; spot spreads over connections of 30 subscriptions each
	exg.WsMaxSubs = func(marketType string) int {
		if marketType == banexg.MarketSpot {
			return wsSpotMaxSubs
		}
		return 0
	}
	exg.Auth, exg.Unwrap, exg.Split = auth, unwrap, split
	// stream keys are not trading, read-only accounts may watch
	for _, method := range []string{MethodSpotPostListenKey, MethodSpotPutListenKey, MethodSpotDelListenKey} {
		exg.Apis[method].Safe = true
	}
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.WsDecode = makeWsDecode(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.WsSubMsgs = exg.wsRequests
	exg.OnWsClose = makeHandleWsClose(exg)
	exg.WsRefreshURL = exg.refreshWsURL
	exg.WsPing = &banexg.WsPing{Every: wsPingEvery, Msg: func(c *banexg.WsClient) interface{} {
		if c.MarketType == banexg.MarketSpot {
			return map[string]string{"method": "PING"}
		}
		return map[string]string{"method": "ping"}
	}}
	exg.CheckWsTimeout = makeCheckWsTimeout(exg)
	exg.Apis[MethodSpotServerTime] = &banexg.Entry{Path: "api/v3/time", Host: HostRest, Method: "GET", Cost: 1}
	exg.Apis[MethodFutServerTime] = &banexg.Entry{Path: "api/v1/contract/ping", Host: HostRest, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`"code":700003`, `"code":513,`, `outside of the recvwindow`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

// Spot plus the contract capabilities that are implemented (leverage brackets and income history are missing for
// full derivatives exchange).
var (
	_ banexg.SpotExchange     = (*MEXC)(nil)
	_ banexg.OrderEditor      = (*MEXC)(nil)
	_ banexg.PositionFetcher  = (*MEXC)(nil)
	_ banexg.PositionWatcher  = (*MEXC)(nil)
	_ banexg.MarkPriceWatcher = (*MEXC)(nil)
	_ banexg.FundingFetcher   = (*MEXC)(nil)
)

var _ banexg.LeverageSetter = (*MEXC)(nil)
