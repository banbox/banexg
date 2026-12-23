package kraken

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func pub(host, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: "GET", Cost: 1}
}

// spotPriv declares a signed Spot endpoint (always POST, form encoded, nonce in the body); risky ones change orders.
func spotPriv(path string, risky bool) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostSpot, Method: "POST", Cost: 2, Auth: true, Risky: risky, Safe: !risky}
}

// futPriv declares a signed Futures endpoint: GET sends a query string, POST/PUT a form body.
func futPriv(method, path string, risky bool) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostFutures, Method: method, Cost: 2, Auth: true, Risky: risky, Safe: !risky}
}

func krakenHosts(spot, futures, wsSpot, wsSpotAuth, wsFutures string) map[string]string {
	return map[string]string{HostSpot: spot, HostFutures: futures, HostWsSpot: wsSpot, HostWsSpotAuth: wsSpotAuth, HostWsFutures: wsFutures}
}

func New(options map[string]interface{}) (*Kraken, *errs.Error) {
	options = withDefaultAccount(options)
	exg := &Kraken{
		wsSeq: make(map[string]int64),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "kraken",
				Name:      "Kraken",
				Countries: []string{"US"},
			},
			RateLimit:  350,
			Options:    options,
			TimeFrames: timeFrames,
			Hosts: &banexg.ExgHosts{
				Prod: krakenHosts("https://api.kraken.com", "https://futures.kraken.com", "wss://ws.kraken.com/v2",
					"wss://ws-auth.kraken.com/v2", "wss://futures.kraken.com/ws/v1"),
				// Only Futures has a sandbox (demo-futures.kraken.com, separate demo keys); Spot has none, its hosts stay empty.
				Test: krakenHosts("", "https://demo-futures.kraken.com", "", "", "wss://demo-futures.kraken.com/ws/v1"),
				Www:  "https://www.kraken.com",
				Doc:  []string{"https://docs.kraken.com/api/", "https://docs.kraken.com/api/docs/futures-api/"},
				Fees: "https://www.kraken.com/features/fee-schedule",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "quote", Taker: 0.004, Maker: 0.0025, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodSpotAssetPairs:  pub(HostSpot, "0/public/AssetPairs"),
				MethodSpotTicker:      pub(HostSpot, "0/public/Ticker"),
				MethodSpotDepth:       pub(HostSpot, "0/public/Depth"),
				MethodSpotOHLC:        pub(HostSpot, "0/public/OHLC"),
				MethodSpotBalanceEx:   spotPriv("0/private/BalanceEx", false),
				MethodSpotAddOrder:    spotPriv("0/private/AddOrder", true),
				MethodSpotAmendOrder:  spotPriv("0/private/AmendOrder", true),
				MethodSpotCancelOrder: spotPriv("0/private/CancelOrder", true),
				MethodSpotOpenOrders:  spotPriv("0/private/OpenOrders", false),
				MethodSpotClosedOrder: spotPriv("0/private/ClosedOrders", false),
				MethodSpotQueryOrders: spotPriv("0/private/QueryOrders", false),
				MethodSpotWsToken:     spotPriv("0/private/GetWebSocketsToken", false),

				MethodFutInstruments: pub(HostFutures, "derivatives/api/v3/instruments"),
				MethodFutTickers:     pub(HostFutures, "derivatives/api/v3/tickers"),
				MethodFutBook:        pub(HostFutures, "derivatives/api/v3/orderbook"),
				MethodFutCandles:     pub(HostFutures, "api/charts/v1/{tick}/{symbol}/{resolution}"),
				MethodFutFunding:     pub(HostFutures, "derivatives/api/v4/historicalfundingrates"),
				MethodFutAccounts:    futPriv("GET", "derivatives/api/v3/accounts", false),
				MethodFutPositions:   futPriv("GET", "derivatives/api/v3/openpositions", false),
				MethodFutOpenOrders:  futPriv("GET", "derivatives/api/v3/openorders", false),
				MethodFutSendOrder:   futPriv("POST", "derivatives/api/v3/sendorder", true),
				MethodFutEditOrder:   futPriv("POST", "derivatives/api/v3/editorder", true),
				MethodFutCancelOrder: futPriv("POST", "derivatives/api/v3/cancelorder", true),
				MethodFutOrderStatus: futPriv("POST", "derivatives/api/v3/orders/status", false),
				MethodFutFills:       futPriv("GET", "derivatives/api/v3/fills", false),
				MethodFutLevPrefs:    futPriv("GET", "derivatives/api/v3/leveragepreferences", false),
				MethodFutSetLevPref:  futPriv("PUT", "derivatives/api/v3/leveragepreferences", true),
				MethodFutTradingInst: futPriv("GET", "derivatives/api/v3/trading/instruments", false),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiWatchMarkPrices:       banexg.HasFail,
					banexg.ApiUnWatchMarkPrices:     banexg.HasFail,
					banexg.ApiWatchPositions:        banexg.HasFail,
					banexg.ApiLoadLeverageBrackets:  banexg.HasFail,
					banexg.ApiGetLeverage:           banexg.HasFail,
					banexg.ApiSetLeverage:           banexg.HasFail,
					banexg.ApiCalcMaintMargin:       banexg.HasFail,
				},
				banexg.MarketLinear: {
					banexg.ApiFetchOrders:   banexg.HasFail,
					banexg.ApiWatchOHLCVs:   banexg.HasFail,
					banexg.ApiUnWatchOHLCVs: banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: OptFuturesApiKey, Doc: "futures API key (separate from the spot key), top level or per account",
						Required: true, Markets: []string{banexg.MarketLinear, banexg.MarketInverse}},
					{Key: OptFuturesSecret, Doc: "futures API secret, per account entry or top level",
						Required: true, Markets: []string{banexg.MarketLinear, banexg.MarketInverse}},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: banexg.ParamCost, Doc: "spot market buy: quote amount to spend instead of a base size"},
						{Key: banexg.ParamTriggerBy, Doc: "futures trigger price source: last (default), mark, index"},
					},
					banexg.ApiSetLeverage: {{Key: banexg.ParamMarginMode, Doc: "cross or isolated; default keeps the configured mode"}},
				},
			},
		},
	}
	// own Sign: Spot and Futures keys differ per account, so the base cannot check the credentials
	exg.Sign, exg.Unwrap = makeSign(exg), unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	each := banexg.WsEach(func(client *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return exg.wsRequest(client, key, method == banexg.WsSubscribe)
	})
	exg.WsSubMsgs = func(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
		if isFutPrivate(client) {
			return exg.futPrivateMsgs(client, method, keys)
		}
		return each(client, method, keys)
	}
	exg.WsReadLimit = 30 * time.Second // spot answers the ping, futures push the heartbeat feed (10s)
	exg.WsAuth = &banexg.WsAuth{Need: isFutPrivate, Login: exg.futLogin, Ack: exg.futAck}
	exg.OnWsClose = func(client *banexg.WsClient, _ *errs.Error) { exg.stream.dropAuth(client) }
	exg.WsPing = &banexg.WsPing{Every: 20 * time.Second, Msg: func(c *banexg.WsClient) interface{} {
		if c.MarketType != banexg.MarketSpot { // futures feeds are busy enough and reject the ping event
			return nil
		}
		return map[string]interface{}{"method": "ping"}
	}}
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "derivatives/api/v3/instruments/status", Host: HostFutures, Method: "GET", Cost: 1}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

// Kraken is a SpotExchange; with the futures market it also has these optional capabilities. It lacks
// IncomeFetcher (the futures account log is not implemented) to be a full derivatives exchange.
var (
	_ banexg.SpotExchange     = (*Kraken)(nil)
	_ banexg.OrderEditor      = (*Kraken)(nil)
	_ banexg.PositionFetcher  = (*Kraken)(nil)
	_ banexg.PositionWatcher  = (*Kraken)(nil)
	_ banexg.LeverageManager  = (*Kraken)(nil)
	_ banexg.FundingFetcher   = (*Kraken)(nil)
	_ banexg.MarkPriceWatcher = (*Kraken)(nil)
	_ banexg.MyTradesFetcher  = (*Kraken)(nil)
)
