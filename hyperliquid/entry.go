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
		wsOrderSz: map[int64]float64{},
		wsFilled:  map[int64]float64{},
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
			// public data needs no credentials; signing requires the Secret (checked in Sign)
			CredKeys: map[string]bool{"Secret": true},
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

var _ banexg.BanExchange = (*Hyperliquid)(nil)
