package bingx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func bingxHosts(rest, wsSpot, wsLinear string) map[string]string {
	return map[string]string{HostRest: rest, HostWsSpot: wsSpot, HostWsLinear: wsLinear}
}

func pub(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: 1}
}

// priv declares a signed endpoint. Parameters always travel in the query string (documented as valid for
// every method); POST/PUT/DELETE endpoints are risky unless marked Safe (listen key).
func priv(method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 2, Auth: true}
}

func New(options map[string]interface{}) (*BingX, *errs.Error) {
	exg := &BingX{
		hedged: make(map[string]bool),
		lkeys:  make(map[string]*listenKey),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "bingx",
				Name:      "BingX",
				Countries: []string{"SG"},
			},
			RateLimit:  50,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: bingxHosts("https://open-api.bingx.com", "wss://open-api-ws.bingx.com/market",
					"wss://open-api-swap.bingx.com/swap-market"),
				// VST (virtual USDT) simulation serves perpetual swaps only; the spot hosts are kept for
				// public market data so spot calls never fall through to production with simulation keys.
				Test: bingxHosts("https://open-api-vst.bingx.com", "wss://open-api-ws.bingx.com/market",
					"wss://vst-open-api-ws.bingx.com/swap-market"),
				Www:  "https://bingx.com",
				Doc:  []string{"https://bingx-api.github.io/docs-v3/"},
				Fees: "https://bingx.com/en/support/articles/360027240173",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "get", Taker: 0.001, Maker: 0.001, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodSpotGetSymbols:    pub("openApi/spot/v1/common/symbols"),
				MethodSpotGetTicker:     pub("openApi/spot/v2/quote/ticker"),
				MethodSpotGetKline:      pub("openApi/spot/v2/quote/klines"),
				MethodSpotGetHisKline:   pub("openApi/market/his/v1/kline"),
				MethodSpotGetDepth:      pub("openApi/spot/v1/market/depth"),
				MethodSpotGetBalance:    priv("GET", "openApi/spot/v1/account/balance"),
				MethodSpotPostOrder:     priv("POST", "openApi/spot/v1/trade/order"),
				MethodSpotCancelOrder:   priv("POST", "openApi/spot/v1/trade/cancel"),
				MethodSpotGetOrder:      priv("GET", "openApi/spot/v1/trade/query"),
				MethodSpotGetOpenOrders: priv("GET", "openApi/spot/v1/trade/openOrders"),
				MethodSpotGetHistory:    priv("GET", "openApi/spot/v1/trade/historyOrders"),
				MethodSpotGetMyTrades:   priv("GET", "openApi/spot/v1/trade/myTrades"),
				MethodLinGetContracts:   pub("openApi/swap/v2/quote/contracts"),
				MethodLinGetTicker:      pub("openApi/swap/v2/quote/ticker"),
				MethodLinGetKline:       pub("openApi/swap/v3/quote/klines"),
				MethodLinGetMarkKline:   pub("openApi/swap/v1/market/markPriceKlines"),
				MethodLinGetDepth:       pub("openApi/swap/v2/quote/depth"),
				MethodLinGetPremium:     pub("openApi/swap/v2/quote/premiumIndex"),
				MethodLinGetFundHist:    pub("openApi/swap/v2/quote/fundingRate"),
				MethodLinGetBalance:     priv("GET", "openApi/swap/v3/user/balance"),
				MethodLinGetPositions:   priv("GET", "openApi/swap/v2/user/positions"),
				MethodLinGetPosMode:     priv("GET", "openApi/swap/v1/positionSide/dual"),
				MethodLinPostPosMode:    priv("POST", "openApi/swap/v1/positionSide/dual"),
				MethodLinPostLeverage:   priv("POST", "openApi/swap/v2/trade/leverage"),
				MethodLinPostMargin:     priv("POST", "openApi/swap/v2/trade/marginType"),
				MethodLinPostOrder:      priv("POST", "openApi/swap/v2/trade/order"),
				MethodLinCancelOrder:    priv("DELETE", "openApi/swap/v2/trade/order"),
				MethodLinGetOrder:       priv("GET", "openApi/swap/v2/trade/order"),
				MethodLinGetOpens:       priv("GET", "openApi/swap/v2/trade/openOrders"),
				MethodLinGetHistory:     priv("GET", "openApi/swap/v2/trade/allOrders"),
				MethodLinGetFills:       priv("GET", "openApi/swap/v2/trade/fillHistory"),
				MethodLinPostAmend:      priv("POST", "openApi/swap/v1/trade/amend"),
				MethodPostListenKey:     priv("POST", "openApi/user/auth/userDataStream"),
				MethodPutListenKey:      priv("PUT", "openApi/user/auth/userDataStream"),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiEditOrder:             banexg.HasFail,
					banexg.ApiSetLeverage:           banexg.HasFail,
					banexg.ApiWatchPositions:        banexg.HasFail,
					banexg.ApiWatchAccountConfig:    banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{
				banexg.ApiCreateOrder: {
					{Key: banexg.ParamCost, Doc: "spot market buy: quote amount to spend (default amount*price)"},
					{Key: banexg.ParamPositionSide, Doc: "swap position side; default follows the account position mode"},
					{Key: banexg.ParamTriggerBy, Doc: "swap trigger price source: last, mark, index"},
				},
				banexg.ApiFetchOrders:   {{Key: ParamStatus, Doc: "spot history filter: FILLED, CANCELED, FAILED"}, {Key: banexg.ParamCurrency, Doc: "swap settlement currency USDT/USDC"}},
				banexg.ApiFetchMyTrades: {{Key: "orderId", Doc: "only fills of this order"}, {Key: banexg.ParamCurrency, Doc: "swap settlement currency USDT/USDC"}},
				banexg.ApiSetLeverage:   {{Key: banexg.ParamPositionSide, Doc: "long/short/both; default all sides of the position mode"}},
			}},
		},
	}
	exg.Auth, exg.Unwrap, exg.Split = auth, unwrap, split
	exg.Apis[MethodPostListenKey].Safe, exg.Apis[MethodPutListenKey].Safe = true, true
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = banexg.WsEach(func(client *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		reqType := "sub"
		if method == banexg.WsUnsubscribe {
			reqType = "unsub"
		}
		return subRequest(reqType, dataTypeOf(key, client.MarketType)), nil
	})
	exg.WsPing = &banexg.WsPing{OnFrame: wsPong}
	exg.WsRefreshURL = exg.refreshWsURL
	exg.PositionModes = positionModeCaps
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "openApi/swap/v2/server/time", Host: HostRest, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`"code":100421`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.SpotExchange         = (*BingX)(nil)
	_ banexg.PositionFetcher      = (*BingX)(nil)
	_ banexg.PositionWatcher      = (*BingX)(nil)
	_ banexg.AccountConfigWatcher = (*BingX)(nil)
	_ banexg.FundingFetcher       = (*BingX)(nil)
	_ banexg.OrderEditor          = (*BingX)(nil)
	_ banexg.MyTradesFetcher      = (*BingX)(nil)
	_ banexg.MarginModeSetter     = (*BingX)(nil)
)

var _ banexg.LeverageSetter = (*BingX)(nil)
