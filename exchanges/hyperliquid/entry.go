package hyperliquid

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func New(options map[string]interface{}) (*Hyperliquid, *errs.Error) {
	name := "Hyperliquid"
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		// markets are cached globally by exchange name; keep testnet apart from mainnet
		name += "-test"
	}
	exg := &Hyperliquid{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "hyperliquid", Name: name, Countries: []string{"US"}},
			// Hyperliquid allows 1200 weight per minute per IP: 50ms per weight unit
			RateLimit:  50,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{HostRest: "https://api.hyperliquid-testnet.xyz", HostWs: "wss://api.hyperliquid-testnet.xyz/ws"},
				Prod: map[string]string{HostRest: "https://api.hyperliquid.xyz", HostWs: "wss://api.hyperliquid.xyz/ws"},
				Www:  "https://hyperliquid.xyz",
				Doc:  []string{"https://hyperliquid.gitbook.io/hyperliquid-docs/for-developers/api"},
				Fees: "https://hyperliquid.gitbook.io/hyperliquid-docs/trading/fees",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "get", Taker: 0.0007, Maker: 0.0004, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.00045, Maker: 0.00015, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodInfo:      {Path: "info", Host: HostRest, Method: "POST", Cost: 2},
				MethodInfoHeavy: {Path: "info", Host: HostRest, Method: "POST", Cost: 20},
				MethodExchange:  {Path: "exchange", Host: HostRest, Method: "POST", Cost: 1, Risky: true},
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {banexg.ApiSetLeverage: banexg.HasFail, banexg.ApiCalcMaintMargin: banexg.HasFail},
			},
			// public data needs no credentials; signing requires the Secret (checked in Sign)
			CredKeys: map[string]bool{"Secret": true, "ApiKey": false}, // ApiKey: the account address when Secret is an agent wallet
			Spec:     spec,
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = banexg.WsEach(func(_ *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return map[string]interface{}{"method": method, "subscription": subscription(key)}, nil
	})
	exg.WsPing = &banexg.WsPing{Every: wsPingPeriod, Msg: func(*banexg.WsClient) interface{} { return []byte(`{"method":"ping"}`) }}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.SpotExchange     = (*Hyperliquid)(nil)
	_ banexg.OrderEditor      = (*Hyperliquid)(nil)
	_ banexg.PositionFetcher  = (*Hyperliquid)(nil)
	_ banexg.IncomeFetcher    = (*Hyperliquid)(nil)
	_ banexg.PositionWatcher  = (*Hyperliquid)(nil)
	_ banexg.LeverageManager  = (*Hyperliquid)(nil)
	_ banexg.FundingFetcher   = (*Hyperliquid)(nil)
	_ banexg.MarkPriceWatcher = (*Hyperliquid)(nil)
)

var (
	_ banexg.AccountConfigWatcher = (*Hyperliquid)(nil)
)
