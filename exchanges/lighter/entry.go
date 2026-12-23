package lighter

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func pub(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: 1}
}

func auth(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: 1, More: map[string]interface{}{"auth": true}}
}

func New(options map[string]interface{}) (*Lighter, *errs.Error) {
	name := "Lighter"
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		// markets are cached globally by exchange name; keep testnet apart from mainnet
		name += "-test"
	}
	exg := &Lighter{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "lighter", Name: name, Countries: []string{"US"}},
			// Standard accounts get 60 requests per minute (Premium/Plus: 24000 weighted); all endpoints cost 1
			// so the default stays inside the Standard limit. Higher tiers can lower Exchange.RateLimit.
			RateLimit:  1000,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{HostRest: "https://api.testnet.lighter.xyz/api/v1", HostRoot: "https://api.testnet.lighter.xyz", HostWs: "wss://api.testnet.lighter.xyz/stream"},
				Prod: map[string]string{HostRest: "https://mainnet.zklighter.elliot.ai/api/v1", HostRoot: "https://mainnet.zklighter.elliot.ai", HostWs: "wss://mainnet.zklighter.elliot.ai/stream"},
				Www:  "https://lighter.xyz",
				Doc:  []string{"https://apidocs.lighter.xyz", "https://docs.lighter.xyz"},
				Fees: "https://docs.lighter.xyz/trading/trading-fees",
			},
			Fees: &banexg.ExgFee{
				// Standard accounts pay no maker/taker fee; Premium accounts pay about 0.004% / 0.028% (see Fees option)
				Main:   &banexg.TradeFee{FeeSide: "get", Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodOrderBookDetails: pub("orderBookDetails"),
				MethodOrderBookOrders:  pub("orderBookOrders"),
				MethodCandles:          pub("candles"),
				MethodFundingRates:     pub("funding-rates"),
				MethodFundings:         pub("fundings"),
				MethodAccount:          pub("account"),
				MethodAccountsByL1:     pub("accountsByL1Address"),
				MethodNextNonce:        pub("nextNonce"),
				MethodActiveOrders:     auth("accountActiveOrders"),
				MethodInactiveOrders:   auth("accountInactiveOrders"),
				MethodTrades:           auth("trades"),
				MethodSendTx:           {Path: "sendTx", Host: HostRest, Method: "POST", Cost: 1, Risky: true},
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {banexg.ApiSetLeverage: banexg.HasFail, banexg.ApiCalcMaintMargin: banexg.HasFail},
			},
			// private calls need the account (UID index, or ApiKey = L1 address) and the API private key (Secret)
			CredKeys: map[string]bool{"Secret": true, "UID|ApiKey": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{{Key: OptApiKeyIndex, Doc: "API key slot 4..254, per account entry or top level", Required: true}},
				Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
					{Key: banexg.ParamClientOrderId, Doc: "integer in 1..2^48-1"},
					{Key: banexg.ParamSlippage, Doc: "price band of market style orders, default 0.05"},
					{Key: banexg.ParamGoodTillDate, Doc: "expiry of resting orders, default 28 days ahead"},
					{Key: ParamApiKeyIndex, Doc: "API key slot of this call"},
					{Key: ParamAccountIndex, Doc: "account index of this call"},
				}},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.WsSubMsgs = banexg.WsEach(func(client *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return exg.subMsg(client, method, key)
	})
	exg.WsPing = &banexg.WsPing{Every: wsPingPeriod, Msg: func(*banexg.WsClient) interface{} { return []byte(`{"type":"ping"}`) }}
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "", Host: HostRoot, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`"code":21711`, `"code":20011`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

// Capabilities: trading, order editing, positions, leverage, funding and the streams below. The ledger
// (IncomeFetcher) and OnchainExchange are not implemented, see readme.md.
var (
	_ banexg.TradingVenue     = (*Lighter)(nil)
	_ banexg.OrderEditor      = (*Lighter)(nil)
	_ banexg.PositionFetcher  = (*Lighter)(nil)
	_ banexg.LeverageManager  = (*Lighter)(nil)
	_ banexg.FundingFetcher   = (*Lighter)(nil)
	_ banexg.OrderBookWatcher = (*Lighter)(nil)
	_ banexg.OHLCVWatcher     = (*Lighter)(nil)
	_ banexg.TradeWatcher     = (*Lighter)(nil)
	_ banexg.MarkPriceWatcher = (*Lighter)(nil)
	_ banexg.MyTradeWatcher   = (*Lighter)(nil)
	_ banexg.BalanceWatcher   = (*Lighter)(nil)
	_ banexg.PositionWatcher  = (*Lighter)(nil)
	_ banexg.MyTradesFetcher  = (*Lighter)(nil)
)

var (
	_ banexg.SpotExchange = (*Lighter)(nil)
)
