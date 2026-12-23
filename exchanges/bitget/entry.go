package bitget

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func bitgetHosts(rest, ws string) map[string]string {
	return map[string]string{
		HostPublic:    "https://" + rest + "/api/v2",
		HostPrivate:   "https://" + rest + "/api/v2",
		HostWsPublic:  "wss://" + ws + "/v2/ws/public",
		HostWsPrivate: "wss://" + ws + "/v2/ws/private",
	}
}

func entry(path, host, method string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: cost, Auth: host == HostPrivate}
}

func New(options map[string]interface{}) (*Bitget, *errs.Error) {
	exg := &Bitget{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "bitget",
				Name:      "Bitget",
				Countries: []string{"SC"},
			},
			RateLimit:  50,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				// Env "test" is Bitget demo trading: same REST host plus the paptrading header, demo ws hosts
				Test:     bitgetHosts("api.bitget.com", "wspap.bitget.com"),
				TestKind: banexg.TestKindHeader,
				Prod:     bitgetHosts("api.bitget.com", "ws.bitget.com"),
				Www:      "https://www.bitget.com",
				Doc:      []string{"https://www.bitget.com/api-doc/common/intro"},
				Fees:     "https://www.bitget.com/fee",
			},
			Apis: map[string]*banexg.Entry{
				MethodSpotGetSymbols:          entry("spot/public/symbols", HostPublic, "GET", 1),
				MethodMixGetContracts:         entry("mix/market/contracts", HostPublic, "GET", 1),
				MethodSpotGetTickers:          entry("spot/market/tickers", HostPublic, "GET", 1),
				MethodMixGetTicker:            entry("mix/market/ticker", HostPublic, "GET", 1),
				MethodMixGetTickers:           entry("mix/market/tickers", HostPublic, "GET", 1),
				MethodSpotGetCandles:          entry("spot/market/candles", HostPublic, "GET", 1),
				MethodSpotGetHistoryCandles:   entry("spot/market/history-candles", HostPublic, "GET", 1),
				MethodMixGetCandles:           entry("mix/market/candles", HostPublic, "GET", 1),
				MethodMixGetHistoryCandles:    entry("mix/market/history-candles", HostPublic, "GET", 1),
				MethodMixGetHistoryMarkCandle: entry("mix/market/history-mark-candles", HostPublic, "GET", 1),
				MethodMixGetHistoryIdxCandle:  entry("mix/market/history-index-candles", HostPublic, "GET", 1),
				MethodSpotGetOrderbook:        entry("spot/market/orderbook", HostPublic, "GET", 1),
				MethodMixGetMergeDepth:        entry("mix/market/merge-depth", HostPublic, "GET", 1),
				MethodMixGetCurrentFundRate:   entry("mix/market/current-fund-rate", HostPublic, "GET", 1),
				MethodMixGetHistoryFundRate:   entry("mix/market/history-fund-rate", HostPublic, "GET", 1),
				MethodMixGetPositionLever:     entry("mix/market/query-position-lever", HostPublic, "GET", 1),

				MethodSpotGetAssets:      entry("spot/account/assets", HostPrivate, "GET", 2),
				MethodMixGetAccounts:     entry("mix/account/accounts", HostPrivate, "GET", 2),
				MethodMixGetAccount:      entry("mix/account/account", HostPrivate, "GET", 2),
				MethodMixGetAllPosition:  entry("mix/position/all-position", HostPrivate, "GET", 2),
				MethodMixGetAccountBill:  entry("mix/account/bill", HostPrivate, "GET", 2),
				MethodSpotGetAccountBill: entry("spot/account/bills", HostPrivate, "GET", 2),

				MethodSpotPostPlaceOrder:    entry("spot/trade/place-order", HostPrivate, "POST", 2),
				MethodSpotPostCancelOrder:   entry("spot/trade/cancel-order", HostPrivate, "POST", 2),
				MethodSpotPostCancelReplace: entry("spot/trade/cancel-replace-order", HostPrivate, "POST", 2),
				MethodSpotGetOrderInfo:      entry("spot/trade/orderInfo", HostPrivate, "GET", 2),
				MethodSpotGetUnfilled:       entry("spot/trade/unfilled-orders", HostPrivate, "GET", 2),
				MethodSpotGetHistoryOrders:  entry("spot/trade/history-orders", HostPrivate, "GET", 2),
				MethodSpotGetFills:          entry("spot/trade/fills", HostPrivate, "GET", 2),
				MethodSpotPostPlanOrder:     entry("spot/trade/place-plan-order", HostPrivate, "POST", 2),
				MethodSpotPostCancelPlan:    entry("spot/trade/cancel-plan-order", HostPrivate, "POST", 2),
				MethodSpotGetPlanPending:    entry("spot/trade/current-plan-order", HostPrivate, "GET", 2),
				MethodSpotGetPlanHistory:    entry("spot/trade/history-plan-order", HostPrivate, "GET", 2),

				MethodMixPostPlaceOrder:   entry("mix/order/place-order", HostPrivate, "POST", 2),
				MethodMixPostCancelOrder:  entry("mix/order/cancel-order", HostPrivate, "POST", 2),
				MethodMixPostModifyOrder:  entry("mix/order/modify-order", HostPrivate, "POST", 2),
				MethodMixGetOrderDetail:   entry("mix/order/detail", HostPrivate, "GET", 2),
				MethodMixGetOrdersPending: entry("mix/order/orders-pending", HostPrivate, "GET", 2),
				MethodMixGetOrdersHistory: entry("mix/order/orders-history", HostPrivate, "GET", 2),
				MethodMixGetFills:         entry("mix/order/fills", HostPrivate, "GET", 2),
				MethodMixPostPlanOrder:    entry("mix/order/place-plan-order", HostPrivate, "POST", 2),
				MethodMixPostTpslOrder:    entry("mix/order/place-tpsl-order", HostPrivate, "POST", 2),
				MethodMixPostCancelPlan:   entry("mix/order/cancel-plan-order", HostPrivate, "POST", 2),
				MethodMixGetPlanPending:   entry("mix/order/orders-plan-pending", HostPrivate, "GET", 2),
				MethodMixGetPlanHistory:   entry("mix/order/orders-plan-history", HostPrivate, "GET", 2),
				MethodMixPostSetLeverage:  entry("mix/account/set-leverage", HostPrivate, "POST", 2),
				MethodMixPostSetMarginMod: entry("mix/account/set-margin-mode", HostPrivate, "POST", 2),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiSetLeverage:           banexg.HasFail,
				},
				banexg.MarketMargin: {
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiSetLeverage:           banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "Password": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{
				banexg.ApiCreateOrder: {
					{Key: banexg.ParamTriggerBy, Doc: "trigger price of plan/tpsl orders: mark (default) or last"},
					{Key: banexg.ParamAlgoOrder, Doc: "place a plan order; implied by triggerPrice/stopLossPrice/takeProfitPrice"},
					{Key: banexg.ParamMarginMode, Doc: "contract margin mode, default the one set by SetMarginMode, else cross"},
				},
				banexg.ApiFetchOpenOrders: {{Key: "planType", Doc: "with algoOrder: only this plan type (normal_plan, profit_loss, track_plan)"}},
				banexg.ApiCancelOrder:     {{Key: "planType", Doc: "plan type of a contract plan order; without it every type is tried"}},
				banexg.ApiFetchTickers:    {{Key: "productType", Doc: "native product type, overrides settleCoins"}},
				banexg.ApiWatchMyTrades:   {{Key: "instType", Doc: "native instType of the private channel, default from the market type"}},
			}},
		},
	}
	exg.Auth, exg.Unwrap = exg.auth, unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = wsSubMsgs
	exg.WsAuth = &banexg.WsAuth{Login: exg.wsLogin, Ack: wsLoginAck}
	exg.WsPing = &banexg.WsPing{Every: 20 * time.Second, Msg: func(*banexg.WsClient) interface{} { return []byte("ping") }} // closes connections silent for 30s
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "public/time", Host: HostPublic, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`"code":"40008"`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.SpotExchange     = (*Bitget)(nil)
	_ banexg.OrderEditor      = (*Bitget)(nil)
	_ banexg.PositionFetcher  = (*Bitget)(nil)
	_ banexg.IncomeFetcher    = (*Bitget)(nil)
	_ banexg.PositionWatcher  = (*Bitget)(nil)
	_ banexg.LeverageManager  = (*Bitget)(nil)
	_ banexg.FundingFetcher   = (*Bitget)(nil)
	_ banexg.MarkPriceWatcher = (*Bitget)(nil)
)
