package alpaca

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// api declares an authenticated endpoint; every Alpaca endpoint, market data included, needs the key pair.
func api(host, method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: 1, Auth: true}
}

func New(options map[string]interface{}) (*Alpaca, *errs.Error) {
	exg := &Alpaca{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "alpaca",
				Name:      "Alpaca",
				Countries: []string{"US"},
			},
			// 200 requests per minute on the Trading API and on the free market data plan
			RateLimit:  300,
			WsMaxConns: 1, // one stream connection per credential
			Options:    options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostTrade: "https://api.alpaca.markets", HostData: "https://data.alpaca.markets",
					HostWsData: "wss://stream.data.alpaca.markets/v2", HostWsTrd: "wss://api.alpaca.markets/stream",
				},
				// paper trading: separate keys, same market data
				Test: map[string]string{
					HostTrade: "https://paper-api.alpaca.markets", HostData: "https://data.alpaca.markets",
					HostWsData: "wss://stream.data.alpaca.markets/v2", HostWsTrd: "wss://paper-api.alpaca.markets/stream",
				},
				Www:  "https://alpaca.markets",
				Doc:  []string{"https://docs.alpaca.markets"},
				Fees: "https://alpaca.markets/disclosures",
			},
			// US equities are commission free (regulatory fees on sells are not modelled)
			Fees: &banexg.ExgFee{
				Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetAssets:      api(HostTrade, "GET", "v2/assets"),
				MethodGetAccount:     api(HostTrade, "GET", "v2/account"),
				MethodGetPositions:   api(HostTrade, "GET", "v2/positions"),
				MethodPostOrder:      api(HostTrade, "POST", "v2/orders"),
				MethodGetOrders:      api(HostTrade, "GET", "v2/orders"),
				MethodGetOrder:       api(HostTrade, "GET", "v2/orders/{order_id}"),
				MethodGetOrderByCid:  api(HostTrade, "GET", "v2/orders:by_client_order_id"),
				MethodPatchOrder:     api(HostTrade, "PATCH", "v2/orders/{order_id}"),
				MethodDelOrder:       api(HostTrade, "DELETE", "v2/orders/{order_id}"),
				MethodGetCalendar:    api(HostTrade, "GET", "v3/calendar/{market}"),
				MethodGetBars:        api(HostData, "GET", "v2/stocks/{symbol}/bars"),
				MethodGetSnapshots:   api(HostData, "GET", "v2/stocks/snapshots"),
				MethodGetLastQuotes:  api(HostData, "GET", "v2/stocks/quotes/latest"),
				MethodGetCorpActions: api(HostData, "GET", "v1/corporate-actions"),
			},
			CredKeys:   map[string]bool{"ApiKey": true, "Secret": true},
			TimeFrames: timeFrames(),
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptFeed, Doc: "market data feed: iex/sip/delayed_sip/boats/overnight/otc, test for the websocket test stream; empty = account default"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: banexg.ParamSession, Doc: "regular (default) or ext"},
						{Key: banexg.ParamTimeInForce, Doc: "DAY (default), GTC, IOC, FOK, OPG, CLS"},
						{Key: "order_class", Doc: "native fields (order_class, take_profit, stop_loss...) are sent as given"},
					},
					banexg.ApiFetchOHLCV:     {{Key: banexg.ParamFeed, Doc: "market data feed of this call"}},
					banexg.ApiFetchTickers:   {{Key: banexg.ParamFeed, Doc: "market data feed of this call"}},
					banexg.ApiFetchOrderBook: {{Key: banexg.ParamFeed, Doc: "market data feed of this call"}},
				},
			},
		},
	}
	exg.Auth = auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.ws.Auth = exg.authMsg
	exg.ws.Msg = func(c *banexg.WsClient, action string, keys []string) interface{} {
		return subMsg(exg.isTradeClient(c), action, keys)
	}
	exg.OnWsReCon = exg.ws.OnReCon
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var _ banexg.TradingVenue = (*Alpaca)(nil)

var (
	_ banexg.MyTradeWatcher   = (*Alpaca)(nil)
	_ banexg.OHLCVWatcher     = (*Alpaca)(nil)
	_ banexg.OrderBookWatcher = (*Alpaca)(nil)
	_ banexg.OrderEditor      = (*Alpaca)(nil)
	_ banexg.PositionFetcher  = (*Alpaca)(nil)
	_ banexg.TradeWatcher     = (*Alpaca)(nil)
)
