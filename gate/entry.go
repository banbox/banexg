package gate

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func gateHosts(rest, wsSpot, wsLinear, wsInverse string) map[string]string {
	return map[string]string{HostRest: rest, HostWsSpot: wsSpot, HostWsLinear: wsLinear, HostWsInverse: wsInverse}
}

func pub(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: 1}
}

// priv declares a signed endpoint. For POST/PUT/PATCH the listed keys go to the query string
// and every other parameter goes to the JSON body; GET/DELETE send everything as query.
func priv(method, path string, query ...string) *banexg.Entry {
	more := map[string]interface{}{"auth": true}
	if len(query) > 0 {
		more["query"] = query
	}
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 2, More: more}
}

func New(options map[string]interface{}) (*Gate, *errs.Error) {
	exg := &Gate{
		accInfos: make(map[string]*accInfo),
		wsFills:  make(map[string]*wsFill),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "gate",
				Name:      "Gate",
				Countries: []string{"VG"},
			},
			RateLimit:  20,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: gateHosts("https://api.gateio.ws/api/v4", "wss://api.gateio.ws/ws/v4/",
					"wss://fx-ws.gateio.ws/v4/ws/usdt", "wss://fx-ws.gateio.ws/v4/ws/btc"),
				// Gate testnet (https://www.gate.com/docs/developers/apiv4/en/#testnet); the BTC futures ws
				// endpoint follows the documented pattern but is not served by the testnet at the time of writing.
				Test: gateHosts("https://api-testnet.gateapi.io/api/v4", "wss://ws-testnet.gate.com/v4/ws/spot",
					"wss://ws-testnet.gate.com/v4/ws/futures/usdt", "wss://ws-testnet.gate.com/v4/ws/futures/btc"),
				Www:  "https://www.gate.com",
				Doc:  []string{"https://www.gate.com/docs/developers/apiv4/"},
				Fees: "https://www.gate.com/fee",
			},
			Fees: &banexg.ExgFee{
				Main:    &banexg.TradeFee{FeeSide: "get", Taker: 0.002, Maker: 0.002, Percentage: true},
				Linear:  &banexg.TradeFee{FeeSide: "quote", Taker: 0.00075, Maker: 0.0002, Percentage: true},
				Inverse: &banexg.TradeFee{FeeSide: "base", Taker: 0.00075, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodSpotGetPairs:        pub("spot/currency_pairs"),
				MethodSpotGetTickers:      pub("spot/tickers"),
				MethodSpotGetBook:         pub("spot/order_book"),
				MethodSpotGetCandles:      pub("spot/candlesticks"),
				MethodSpotGetAccounts:     priv("GET", "spot/accounts"),
				MethodSpotGetOpenOrders:   priv("GET", "spot/open_orders"),
				MethodSpotGetOrders:       priv("GET", "spot/orders"),
				MethodSpotGetMyTrades:     priv("GET", "spot/my_trades"),
				MethodSpotPostOrder:       priv("POST", "spot/orders"),
				MethodSpotGetOrder:        priv("GET", "spot/orders/{order_id}"),
				MethodSpotDelOrder:        priv("DELETE", "spot/orders/{order_id}"),
				MethodSpotPatchOrder:      priv("PATCH", "spot/orders/{order_id}", "currency_pair", "account"),
				MethodSpotPostPriceOrder:  priv("POST", "spot/price_orders"),
				MethodSpotGetPriceOrders:  priv("GET", "spot/price_orders"),
				MethodSpotGetPriceOrder:   priv("GET", "spot/price_orders/{order_id}"),
				MethodSpotDelPriceOrder:   priv("DELETE", "spot/price_orders/{order_id}"),
				MethodFutGetContracts:     pub("futures/{settle}/contracts"),
				MethodFutGetContract:      pub("futures/{settle}/contracts/{contract}"),
				MethodFutGetTickers:       pub("futures/{settle}/tickers"),
				MethodFutGetBook:          pub("futures/{settle}/order_book"),
				MethodFutGetCandles:       pub("futures/{settle}/candlesticks"),
				MethodFutGetFunding:       pub("futures/{settle}/funding_rate"),
				MethodFutGetRiskTiers:     pub("futures/{settle}/risk_limit_tiers"),
				MethodFutGetAccounts:      priv("GET", "futures/{settle}/accounts"),
				MethodFutGetAccountBook:   priv("GET", "futures/{settle}/account_book"),
				MethodFutGetPositions:     priv("GET", "futures/{settle}/positions"),
				MethodFutGetPosition:      priv("GET", "futures/{settle}/positions/{contract}"),
				MethodFutGetDualPosition:  priv("GET", "futures/{settle}/dual_comp/positions/{contract}"),
				MethodFutPostLeverage:     priv("POST", "futures/{settle}/positions/{contract}/leverage", "leverage", "cross_leverage_limit"),
				MethodFutPostDualLeverage: priv("POST", "futures/{settle}/dual_comp/positions/{contract}/leverage", "leverage", "cross_leverage_limit"),
				MethodFutPostCrossMode:    priv("POST", "futures/{settle}/positions/cross_mode"),
				MethodFutPostDualCross:    priv("POST", "futures/{settle}/dual_comp/positions/cross_mode"),
				MethodFutPostOrder:        priv("POST", "futures/{settle}/orders"),
				MethodFutGetOrder:         priv("GET", "futures/{settle}/orders/{order_id}"),
				MethodFutDelOrder:         priv("DELETE", "futures/{settle}/orders/{order_id}"),
				MethodFutPutOrder:         priv("PUT", "futures/{settle}/orders/{order_id}"),
				MethodFutGetOrders:        priv("GET", "futures/{settle}/orders"),
				MethodFutGetOrdersRange:   priv("GET", "futures/{settle}/orders_timerange"),
				MethodFutGetMyTrades:      priv("GET", "futures/{settle}/my_trades"),
				MethodFutGetMyTradesRange: priv("GET", "futures/{settle}/my_trades_timerange"),
				MethodFutPostPriceOrder:   priv("POST", "futures/{settle}/price_orders"),
				MethodFutGetPriceOrders:   priv("GET", "futures/{settle}/price_orders"),
				MethodFutGetPriceOrder:    priv("GET", "futures/{settle}/price_orders/{order_id}"),
				MethodFutDelPriceOrder:    priv("DELETE", "futures/{settle}/price_orders/{order_id}"),
				MethodAccountGetDetail:    priv("GET", "account/detail"),
				MethodUnifiedGetAccounts:  priv("GET", "unified/accounts"),
			},
			Has: map[string]map[string]int{
				"": {
					banexg.ApiFetchTicker:           banexg.HasOk,
					banexg.ApiFetchTickers:          banexg.HasOk,
					banexg.ApiFetchTickerPrice:      banexg.HasOk,
					banexg.ApiLoadLeverageBrackets:  banexg.HasOk,
					banexg.ApiFetchCurrencies:       banexg.HasFail,
					banexg.ApiGetLeverage:           banexg.HasOk,
					banexg.ApiFetchOHLCV:            banexg.HasOk,
					banexg.ApiFetchOrderBook:        banexg.HasOk,
					banexg.ApiFetchOrder:            banexg.HasOk,
					banexg.ApiFetchOrders:           banexg.HasOk,
					banexg.ApiFetchBalance:          banexg.HasOk,
					banexg.ApiFetchAccountPositions: banexg.HasOk,
					banexg.ApiFetchPositions:        banexg.HasOk,
					banexg.ApiFetchOpenOrders:       banexg.HasOk,
					banexg.ApiCreateOrder:           banexg.HasOk,
					banexg.ApiEditOrder:             banexg.HasOk,
					banexg.ApiCancelOrder:           banexg.HasOk,
					banexg.ApiSetLeverage:           banexg.HasOk,
					banexg.ApiCalcMaintMargin:       banexg.HasOk,
					banexg.ApiWatchOrderBooks:       banexg.HasOk,
					banexg.ApiUnWatchOrderBooks:     banexg.HasOk,
					banexg.ApiWatchOHLCVs:           banexg.HasOk,
					banexg.ApiUnWatchOHLCVs:         banexg.HasOk,
					banexg.ApiWatchMarkPrices:       banexg.HasOk,
					banexg.ApiUnWatchMarkPrices:     banexg.HasOk,
					banexg.ApiWatchTrades:           banexg.HasOk,
					banexg.ApiUnWatchTrades:         banexg.HasOk,
					banexg.ApiWatchMyTrades:         banexg.HasOk,
					banexg.ApiWatchBalance:          banexg.HasOk,
					banexg.ApiWatchPositions:        banexg.HasOk,
					banexg.ApiWatchAccountConfig:    banexg.HasOk,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.CheckWsTimeout = makeCheckWsTimeout(exg)
	err := exg.Init()
	return exg, err
}

func NewExchange(options map[string]interface{}) (banexg.BanExchange, *errs.Error) {
	return New(options)
}
