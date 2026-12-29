package deribit

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func pub(path string) *banexg.Entry {
	return &banexg.Entry{Path: "public/" + path, Host: HostRest, Method: "GET", Cost: 1}
}

// priv declares a signed endpoint; every Deribit method is a GET with query parameters over HTTP.
func priv(path string) *banexg.Entry {
	return &banexg.Entry{Path: "private/" + path, Host: HostRest, Method: "GET", Cost: 1, Auth: true}
}

// trade is a private endpoint that places, changes or cancels orders (GET, so Risky is not derived).
func trade(path string) *banexg.Entry {
	api := priv(path)
	api.Risky = true
	return api
}

func New(options map[string]interface{}) (*Deribit, *errs.Error) {
	exg := &Deribit{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "deribit",
				Name:      "Deribit",
				Countries: []string{"PA"},
			},
			// non-matching-engine requests cost 500 credits with a 10000 credits/s refill: 20 requests/s sustained
			RateLimit:  50,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostRest: "https://www.deribit.com/api/v2", HostWs: "wss://www.deribit.com/ws/api/v2"},
				Test: map[string]string{HostRest: "https://test.deribit.com/api/v2", HostWs: "wss://test.deribit.com/ws/api/v2"},
				Www:  "https://www.deribit.com",
				Doc:  []string{"https://docs.deribit.com"},
				Fees: "https://www.deribit.com/kb/fees",
			},
			Fees: &banexg.ExgFee{
				Main:    &banexg.TradeFee{FeeSide: "get", Taker: 0.0005, Maker: 0.0002, Percentage: true},
				Linear:  &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0002, Percentage: true},
				Inverse: &banexg.TradeFee{FeeSide: "base", Taker: 0.0005, Maker: 0.0002, Percentage: true},
				Option:  &banexg.TradeFee{FeeSide: "base", Taker: 0.0003, Maker: 0.0003, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetInstruments:    pub("get_instruments"),
				MethodGetTicker:         pub("ticker"),
				MethodGetBookSummary:    pub("get_book_summary_by_currency"),
				MethodGetOrderBook:      pub("get_order_book"),
				MethodGetChart:          pub("get_tradingview_chart_data"),
				MethodGetFundingHistory: pub("get_funding_rate_history"),
				MethodGetSummaries:      priv("get_account_summaries"),
				MethodGetPositions:      priv("get_positions"),
				MethodBuy:               trade("buy"),
				MethodSell:              trade("sell"),
				MethodCancel:            trade("cancel"),
				MethodEdit:              trade("edit"),
				MethodGetOrderState:     priv("get_order_state"),
				MethodGetOrderTrades:    priv("get_user_trades_by_order"),
				MethodGetOpenOrders:     priv("get_open_orders"),
				MethodGetOpenOrdersBy:   priv("get_open_orders_by_instrument"),
				MethodGetOrderHistory:   priv("get_order_history_by_instrument"),
				MethodGetUserTrades:     priv("get_user_trades_by_instrument_and_time"),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiWatchMarkPrices:       banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
				{Key: banexg.ParamTriggerBy, Doc: "trigger price source of stop/take orders: last (default), mark, index"},
				{Key: banexg.ParamClientOrderId, Doc: "sent as the order label, at most 64 characters"},
			}}},
		},
	}
	exg.Auth, exg.Unwrap = auth, unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsDecode = banexg.DecodeWsMap
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.CheckWsTimeout = makeCheckWsTimeout(exg)
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "public/get_time", Host: HostRest, Method: "GET", Cost: 1}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.SpotExchange     = (*Deribit)(nil)
	_ banexg.OrderEditor      = (*Deribit)(nil)
	_ banexg.PositionFetcher  = (*Deribit)(nil)
	_ banexg.FundingFetcher   = (*Deribit)(nil)
	_ banexg.MarkPriceWatcher = (*Deribit)(nil)
	_ banexg.GreeksFetcher    = (*Deribit)(nil)
	_ banexg.MyTradesFetcher  = (*Deribit)(nil)
)
