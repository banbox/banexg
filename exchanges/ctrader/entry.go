package ctrader

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func New(options map[string]interface{}) (*CTrader, *errs.Error) {
	exg := &CTrader{
		sessions: map[string]*sess{},
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:   "ctrader",
				Name: "cTrader",
				// Forex/CFD brokers trade 24x5; the exact weekly schedule and holidays are per symbol (FetchCalendar).
				NoHoliday: false,
				FullDay:   true,
			},
			RateLimit:  25,
			Options:    options,
			TimeFrames: periodNames,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostWs: "wss://live.ctraderapi.com:5036"},
				Test: map[string]string{HostWs: "wss://demo.ctraderapi.com:5036"},
				Www:  "https://ctrader.com",
				Doc:  []string{"https://help.ctrader.com/open-api/"},
			},
			// Trading cost is the spread plus a per-symbol commission (Market.Info commissionType / preciseTradingCommissionRate).
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{},
			// ApiKey: app client id, Secret: app client secret, Token: access token, UID: ctidTraderAccountId
			// (optional when the token has exactly one account in the environment). Refresh token: banexg.OptRefreshToken.
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "Token": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptUID, Doc: "ctidTraderAccountId; optional when the token has one account in the environment"},
					{Key: banexg.OptRefreshToken, Doc: "OAuth refresh token (account Creds key or option); it rotates"},
					{Key: banexg.OptOnToken, Doc: "FuncOnToken: persist the new pair, the old one is invalidated"},
				},
				Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
					{Key: ParamSlippageInPoints, Doc: "slippage in points instead of the slippage ratio"},
					{Key: ParamStopTrigger, Doc: "TRADE, OPPOSITE, DOUBLE_TRADE or DOUBLE_OPPOSITE; triggerBy bid/ask covers the first two"},
					{Key: banexg.ParamPositionId, Doc: "position to close (market) or protect"},
				}},
			},
		},
	}
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.WsReplayFn = exg.replayHandles()
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.TradingVenue     = (*CTrader)(nil)
	_ banexg.OrderEditor      = (*CTrader)(nil)
	_ banexg.PositionFetcher  = (*CTrader)(nil)
	_ banexg.OrderBookWatcher = (*CTrader)(nil)
	_ banexg.OHLCVWatcher     = (*CTrader)(nil)
	_ banexg.MyTradeWatcher   = (*CTrader)(nil)
	_ banexg.BalanceWatcher   = (*CTrader)(nil)
	_ banexg.PositionWatcher  = (*CTrader)(nil)
	_ banexg.MyTradesFetcher  = (*CTrader)(nil)
	_ banexg.SwapRateFetcher  = (*CTrader)(nil)
	_ banexg.CalendarProvider = (*CTrader)(nil)
)
