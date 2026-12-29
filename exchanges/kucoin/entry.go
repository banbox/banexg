package kucoin

import (
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func pub(host, method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: 1}
}

func priv(host, method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: 2, Auth: true}
}

func New(options map[string]interface{}) (*KuCoin, *errs.Error) {
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "kucoin discontinued its sandbox, only production is available")
	}
	hosts := map[string]string{HostSpot: "https://api.kucoin.com", HostFutures: "https://api-futures.kucoin.com"}
	exg := &KuCoin{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "kucoin",
				Name:      "KuCoin",
				Countries: []string{"SC"},
			},
			// The classic spot pool allows 4000 weight / 30s at VIP0 and futures 2000 / 30s; a request costs 1-5.
			RateLimit:  30,
			Options:    options,
			TimeFrames: spotTFMap, // futures serve a subset (futTFMap)
			Hosts: &banexg.ExgHosts{
				Prod: hosts,
				Test: hosts, // no sandbox: New rejects OptEnv=test
				Www:  "https://www.kucoin.com",
				Doc:  []string{"https://www.kucoin.com/docs-new"},
				Fees: "https://www.kucoin.com/vip/level",
			},
			Fees: &banexg.ExgFee{
				Main:    &banexg.TradeFee{FeeSide: "get", Taker: 0.001, Maker: 0.001, Percentage: true},
				Linear:  &banexg.TradeFee{FeeSide: "quote", Taker: 0.0006, Maker: 0.0002, Percentage: true},
				Inverse: &banexg.TradeFee{FeeSide: "base", Taker: 0.0006, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodServerTime:      pub(HostSpot, "GET", "api/v1/timestamp"),
				MethodSpotBullet:      pub(HostSpot, "POST", "api/v1/bullet-public"),
				MethodSpotBulletPriv:  priv(HostSpot, "POST", "api/v1/bullet-private"),
				MethodFutBullet:       pub(HostFutures, "POST", "api/v1/bullet-public"),
				MethodFutBulletPriv:   priv(HostFutures, "POST", "api/v1/bullet-private"),
				MethodSpotGetSymbols:  pub(HostSpot, "GET", "api/v2/symbols"),
				MethodSpotGetTickers:  pub(HostSpot, "GET", "api/v1/market/allTickers"),
				MethodSpotGetBook:     pub(HostSpot, "GET", "api/v1/market/orderbook/level2_{size}"),
				MethodSpotGetCandles:  pub(HostSpot, "GET", "api/v1/market/candles"),
				MethodSpotGetAccounts: priv(HostSpot, "GET", "api/v1/accounts"),
				MethodSpotPostOrder:   priv(HostSpot, "POST", "api/v1/hf/orders"),
				MethodSpotGetOrder:    priv(HostSpot, "GET", "api/v1/hf/orders/{orderId}"),
				MethodSpotGetOrderCli: priv(HostSpot, "GET", "api/v1/hf/orders/client-order/{clientOid}"),
				MethodSpotDelOrder:    priv(HostSpot, "DELETE", "api/v1/hf/orders/{orderId}"),
				MethodSpotDelOrderCli: priv(HostSpot, "DELETE", "api/v1/hf/orders/client-order/{clientOid}"),
				MethodSpotAlterOrder:  priv(HostSpot, "POST", "api/v1/hf/orders/alter"),
				MethodSpotGetOpen:     priv(HostSpot, "GET", "api/v1/hf/orders/active"),
				MethodSpotGetOpenSyms: priv(HostSpot, "GET", "api/v1/hf/orders/active/symbols"),
				MethodSpotGetDone:     priv(HostSpot, "GET", "api/v1/hf/orders/done"),
				MethodSpotGetFills:    priv(HostSpot, "GET", "api/v1/hf/fills"),
				MethodFutGetContracts: pub(HostFutures, "GET", "api/v1/contracts/active"),
				MethodFutGetTickers:   pub(HostFutures, "GET", "api/v1/allTickers"),
				MethodFutGetBook:      pub(HostFutures, "GET", "api/v1/level2/depth{size}"),
				MethodFutGetCandles:   pub(HostFutures, "GET", "api/v1/kline/query"),
				MethodFutGetFunding:   pub(HostFutures, "GET", "api/v1/funding-rate/{symbol}/current"),
				MethodFutGetFundHist:  pub(HostFutures, "GET", "api/v1/contract/funding-rates"),
				MethodFutGetRiskLimit: pub(HostFutures, "GET", "api/v1/contracts/risk-limit/{symbol}"),
				MethodFutGetAccount:   priv(HostFutures, "GET", "api/v1/account-overview"),
				MethodFutGetPositions: priv(HostFutures, "GET", "api/v1/positions"),
				MethodFutPostOrder:    priv(HostFutures, "POST", "api/v1/orders"),
				MethodFutGetOrder:     priv(HostFutures, "GET", "api/v1/orders/{orderId}"),
				MethodFutGetOrderCli:  priv(HostFutures, "GET", "api/v1/orders/byClientOid"),
				MethodFutDelOrder:     priv(HostFutures, "DELETE", "api/v1/orders/{orderId}"),
				MethodFutDelOrderCli:  priv(HostFutures, "DELETE", "api/v1/orders/client-order/{clientOid}"),
				MethodFutGetOrders:    priv(HostFutures, "GET", "api/v1/orders"),
				MethodFutGetStops:     priv(HostFutures, "GET", "api/v1/stopOrders"),
				MethodFutGetFills:     priv(HostFutures, "GET", "api/v1/fills"),
				MethodFutGetCrossLev:  priv(HostFutures, "GET", "api/v2/getCrossUserLeverage"),
				MethodFutPostCrossLev: priv(HostFutures, "POST", "api/v2/changeCrossUserLeverage"),
				MethodFutPostMargin:   priv(HostFutures, "POST", "api/v2/position/changeMarginMode"),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiSetLeverage:     banexg.HasFail,
					banexg.ApiWatchMarkPrices: banexg.HasFail,
					banexg.ApiWatchPositions:  banexg.HasFail,
				},
				banexg.MarketLinear:  {banexg.ApiEditOrder: banexg.HasFail},
				banexg.MarketInverse: {banexg.ApiEditOrder: banexg.HasFail},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "Password": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
				{Key: banexg.ParamLeverage, Doc: "futures order leverage, default the current one of the symbol"},
				{Key: banexg.ParamTriggerBy, Doc: "futures stop price source: last (default), mark, index"},
				{Key: banexg.ParamTriggerDirection, Doc: "futures stop direction; default derived from side and stop loss / take profit"},
				{Key: banexg.ParamMarginMode, Doc: "futures order margin mode: cross or isolated"},
				{Key: banexg.ParamSelfTradePrevention, Doc: "native stp value: CN, CO, CB, DC"},
			}}},
		},
	}
	exg.Auth, exg.Unwrap = auth, unwrap
	// the private bullet endpoints only issue a stream token
	exg.Apis[MethodSpotBulletPriv].Safe, exg.Apis[MethodFutBulletPriv].Safe = true, true
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.WsRefreshURL = func(_, marketType, accName string) (string, error) { return exg.freshWsURL(marketType, accName) }
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = banexg.WsEach(func(_ *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return wsRequest(key, method), nil
	})
	exg.WsPing = &banexg.WsPing{Every: wsPingEvery, Msg: func(*banexg.WsClient) interface{} {
		return map[string]interface{}{"id": strconv.FormatInt(time.Now().UnixNano(), 10), "type": "ping"}
	}}
	exg.Apis[MethodSpotServerTime] = &banexg.Entry{Path: "api/v1/timestamp", Host: HostSpot, Method: "GET", Cost: 1}
	exg.Apis[MethodFutServerTime] = &banexg.Entry{Path: "api/v1/timestamp", Host: HostFutures, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`"code":"400002"`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var _ banexg.SpotExchange = (*KuCoin)(nil)

var (
	_ banexg.FundingFetcher   = (*KuCoin)(nil)
	_ banexg.LeverageManager  = (*KuCoin)(nil)
	_ banexg.MarkPriceWatcher = (*KuCoin)(nil)
	_ banexg.OrderEditor      = (*KuCoin)(nil)
	_ banexg.PositionFetcher  = (*KuCoin)(nil)
	_ banexg.PositionWatcher  = (*KuCoin)(nil)
)
