package htx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func htxHosts() map[string]string {
	return map[string]string{
		HostSpot:        "https://api.huobi.pro",
		HostLinear:      "https://api.hbdm.com",
		HostWsSpot:      "wss://api.huobi.pro/ws",
		HostWsSpotPri:   "wss://api.huobi.pro/ws/v2",
		HostWsLinear:    "wss://api.hbdm.com/linear-swap-ws",
		HostWsLinearPri: "wss://api.hbdm.com/ws/v5/notification",
		HostWsInverse:   "wss://api.hbdm.com/swap-ws",
	}
}

func pub(host, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: "GET", Cost: 1}
}

// query declares a signed POST endpoint that only reads (no trade guard, safe to retry).
func query(host, path string) *banexg.Entry {
	e := priv(host, "POST", path)
	e.Safe = true
	return e
}

// priv declares a signed endpoint; GET signs every parameter, POST sends a JSON body signed by query auth params only.
func priv(host, method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: 2, Auth: true}
}

func New(options map[string]interface{}) (*HTX, *errs.Error) {
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "htx has no testnet, only production is available")
	}
	exg := &HTX{
		spotIDs: make(map[string]string),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "htx",
				Name:      "HTX",
				Countries: []string{"SC"},
			},
			RateLimit:  50,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: htxHosts(),
				Www:  "https://www.htx.com",
				Doc:  []string{"https://www.htx.com/en-us/opend/newApiPages/"},
				Fees: "https://www.htx.com/support/360000312042",
			},
			Fees: &banexg.ExgFee{
				Main:    &banexg.TradeFee{FeeSide: "get", Taker: 0.002, Maker: 0.002, Percentage: true},
				Linear:  &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0002, Percentage: true},
				Inverse: &banexg.TradeFee{FeeSide: "base", Taker: 0.0005, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodSpotGetSymbols:     pub(HostSpot, "v1/settings/common/market-symbols"),
				MethodSpotGetTickers:     pub(HostSpot, "market/tickers"),
				MethodSpotGetKline:       pub(HostSpot, "market/history/kline"),
				MethodSpotGetDepth:       pub(HostSpot, "market/depth"),
				MethodSpotGetAccounts:    priv(HostSpot, "GET", "v1/account/accounts"),
				MethodSpotGetBalance:     priv(HostSpot, "GET", "v1/account/accounts/{account-id}/balance"),
				MethodSpotPostOrder:      priv(HostSpot, "POST", "v1/order/orders/place"),
				MethodSpotCancelOrder:    priv(HostSpot, "POST", "v1/order/orders/{order-id}/submitCancel"),
				MethodSpotCancelByCid:    priv(HostSpot, "POST", "v1/order/orders/submitCancelClientOrder"),
				MethodSpotGetOrder:       priv(HostSpot, "GET", "v1/order/orders/{order-id}"),
				MethodSpotGetOrderByCid:  priv(HostSpot, "GET", "v1/order/orders/getClientOrder"),
				MethodSpotGetOpenOrders:  priv(HostSpot, "GET", "v1/order/openOrders"),
				MethodSpotGetOrders:      priv(HostSpot, "GET", "v1/order/orders"),
				MethodSpotGetMatches:     priv(HostSpot, "GET", "v1/order/matchresults"),
				MethodLinGetContracts:    pub(HostLinear, "linear-swap-api/v1/swap_contract_info"),
				MethodLinGetTickers:      pub(HostLinear, "v2/linear-swap-ex/market/detail/batch_merged"),
				MethodLinGetKline:        pub(HostLinear, "linear-swap-ex/market/history/kline"),
				MethodLinGetMarkKline:    pub(HostLinear, "index/market/history/linear_swap_mark_price_kline"),
				MethodLinGetPremiumKline: pub(HostLinear, "index/market/history/linear_swap_premium_index_kline"),
				MethodInvGetMarkKline:    pub(HostLinear, "index/market/history/swap_mark_price_kline"),
				MethodInvGetPremiumKline: pub(HostLinear, "index/market/history/swap_premium_index_kline"),
				MethodGetIndexKline:      pub(HostLinear, "index/market/history/index"),
				MethodLinGetDepth:        pub(HostLinear, "linear-swap-ex/market/depth"),
				MethodLinGetFunding:      pub(HostLinear, "v5/market/funding_rate"),
				MethodLinGetFundHist:     pub(HostLinear, "v5/market/funding_rate_history"),
				MethodLinGetBalance:      priv(HostLinear, "GET", "v5/account/balance"),
				MethodLinGetPositions:    priv(HostLinear, "GET", "v5/trade/position/opens"),
				MethodLinPostLeverage:    priv(HostLinear, "POST", "v5/position/lever"),
				MethodLinPostOrder:       priv(HostLinear, "POST", "v5/trade/order"),
				MethodLinCancelOrder:     priv(HostLinear, "POST", "v5/trade/cancel_order"),
				MethodLinGetOrder:        priv(HostLinear, "GET", "v5/trade/order"),
				MethodLinGetOpens:        priv(HostLinear, "GET", "v5/trade/order/opens"),
				MethodLinGetHistory:      priv(HostLinear, "GET", "v5/trade/order/history"),
				MethodLinGetFills:        priv(HostLinear, "GET", "v5/trade/order/details"),
				MethodInvGetContracts:    pub(HostLinear, "swap-api/v1/swap_contract_info"),
				MethodInvGetTickers:      pub(HostLinear, "v2/swap-ex/market/detail/batch_merged"),
				MethodInvGetKline:        pub(HostLinear, "swap-ex/market/history/kline"),
				MethodInvGetDepth:        pub(HostLinear, "swap-ex/market/depth"),
				MethodInvGetFunding:      pub(HostLinear, "swap-api/v1/swap_batch_funding_rate"),
				MethodInvPostOrder:       priv(HostLinear, "POST", "swap-api/v1/swap_order"),
				MethodInvCancelOrder:     priv(HostLinear, "POST", "swap-api/v1/swap_cancel"),
				MethodInvGetOrder:        query(HostLinear, "swap-api/v1/swap_order_info"),
				MethodInvGetOpens:        query(HostLinear, "swap-api/v1/swap_openorders"),
				MethodLinPostAlgo:        priv(HostLinear, "POST", "v5/algo/order"),
				MethodLinCancelAlgo:      priv(HostLinear, "POST", "v5/algo/cancel_orders"),
				MethodLinGetAlgo:         priv(HostLinear, "GET", "v5/algo/order"),
				MethodLinGetAlgoOpens:    priv(HostLinear, "GET", "v5/algo/order/opens"),
				MethodLinGetAlgoHistory:  priv(HostLinear, "GET", "v5/algo/order/history"),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {banexg.ApiSetLeverage: banexg.HasFail},
				banexg.MarketInverse: {
					banexg.ApiSetLeverage:           banexg.HasFail,
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiFetchBalance:          banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{
				banexg.ApiCreateOrder: {
					{Key: banexg.ParamLeverage, Doc: "inverse swaps: required, the leverage set for the contract"},
					{Key: banexg.ParamTriggerDirection, Doc: "spot trigger orders: override the side-derived direction"},
					{Key: banexg.ParamMarginMode, Doc: "linear swaps: cross (default) or isolated"},
				},
				banexg.ApiFetchOrders: {
					{Key: ParamStates, Doc: "order states to list, default all finished ones"},
					{Key: banexg.ParamAlgoOrder, Doc: "contracts: list trigger/sl/tp orders instead"},
				},
			}},
		},
	}
	exg.Auth, exg.Split, exg.Unwrap = auth, split, unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	publicMsgs := banexg.WsEach(func(_ *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		if method == banexg.WsUnsubscribe {
			return subRequest("unsub", key), nil
		}
		return subRequest("sub", key), nil
	})
	exg.WsSubMsgs = func(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
		if client.AccName != "" {
			return privateMsgs(client, method, keys)
		}
		return publicMsgs(client, method, keys)
	}
	exg.WsPing = &banexg.WsPing{OnFrame: wsPong}
	exg.WsAuth = &banexg.WsAuth{Login: exg.privateLogin, Ack: authAck}
	exg.Apis[MethodSpotServerTime] = &banexg.Entry{Path: "v1/common/timestamp", Host: HostSpot, Method: "GET", Cost: 1}
	exg.Apis[MethodSwapServerTime] = &banexg.Entry{Path: "api/v1/timestamp", Host: HostLinear, Method: "GET", Cost: 1}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var _ banexg.TradingVenue = (*HTX)(nil)
var _ banexg.SpotExchange = (*HTX)(nil)
var _ banexg.PositionFetcher = (*HTX)(nil)
var _ banexg.PositionWatcher = (*HTX)(nil)
var _ banexg.AccountConfigWatcher = (*HTX)(nil)

var (
	_ banexg.FundingFetcher = (*HTX)(nil)
)

var _ banexg.LeverageSetter = (*HTX)(nil)
