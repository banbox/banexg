package massive

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// api declares an authenticated REST endpoint: every Massive endpoint needs the key.
func api(method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 1}
}

func New(options map[string]interface{}) (*Massive, *errs.Error) {
	exg := &Massive{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "massive",
				Name:      "Massive",
				Countries: []string{"US"},
			},
			// paid plans have no request limit; the free Basic plan allows 5 requests a minute (see banexg.OptMinIntervalMs)
			RateLimit: 50,
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostRest:      "https://api.massive.com",
					HostWsRT:      "wss://socket.massive.com",
					HostWsDelayed: "wss://delayed.massive.com",
				},
				Www: "https://massive.com",
				Doc: []string{"https://massive.com/docs"},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetTickers:   api("GET", "v3/reference/tickers"),
				MethodGetAggs:      api("GET", "v2/aggs/ticker/{ticker}/range/{multiplier}/{timespan}/{from}/{to}"),
				MethodGetSnapshot:  api("GET", "v2/snapshot/locale/us/markets/stocks/tickers/{ticker}"),
				MethodGetSnapshots: api("GET", "v2/snapshot/locale/us/markets/stocks/tickers"),
				MethodGetLastQuote: api("GET", "v2/last/nbbo/{ticker}"),
				MethodGetSplits:    api("GET", "stocks/v1/splits"),
				MethodGetDividends: api("GET", "stocks/v1/dividends"),
				MethodGetHolidays:  api("GET", "v1/marketstatus/upcoming"),
				MethodGetIncome:    api("GET", "stocks/financials/v1/income-statements"),
				MethodGetBalance:   api("GET", "stocks/financials/v1/balance-sheets"),
				MethodGetCashflow:  api("GET", "stocks/financials/v1/cash-flow-statements"),
				MethodGetRatios:    api("GET", "stocks/financials/v1/ratios"),
			},
			CredKeys:   map[string]bool{"ApiKey": true},
			WsMaxConns: 1, // one connection per asset class and key
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptAssets, Doc: "asset classes to list: stock, etf (default both)"},
					{Key: OptTypes, Doc: "Massive reference ticker types (comma separated), overrides Assets"},
					{Key: banexg.OptSymbols, Doc: "load only these symbols (one request each)"},
					{Key: banexg.OptFeed, Doc: "websocket cluster: realtime (default) or delayed"},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiWatchTrades:     {{Key: banexg.ParamFeed, Doc: "websocket cluster: realtime or delayed"}},
					banexg.ApiWatchOrderBooks: {{Key: banexg.ParamFeed, Doc: "websocket cluster: realtime or delayed"}},
					banexg.ApiWatchOHLCVs:     {{Key: banexg.ParamFeed, Doc: "websocket cluster: realtime or delayed"}},
				},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.ws.Auth = exg.authMsg
	exg.ws.Msg = func(_ *banexg.WsClient, action string, keys []string) interface{} { return subMsg(action, keys) }
	exg.OnWsReCon = exg.ws.OnReCon
	exg.Self = exg
	err := exg.Init()
	exg.MarketsKey = exg.types // the catalog of the chosen reference ticker types
	return exg, err
}

var (
	_ banexg.DataSource           = (*Massive)(nil)
	_ banexg.OrderBookWatcher     = (*Massive)(nil)
	_ banexg.OHLCVWatcher         = (*Massive)(nil)
	_ banexg.TradeWatcher         = (*Massive)(nil)
	_ banexg.CalendarProvider     = (*Massive)(nil)
	_ banexg.CalendarSpanProvider = (*Massive)(nil)
	_ banexg.CorpActionFetcher    = (*Massive)(nil)
	_ banexg.FundamentalsFetcher  = (*Massive)(nil)
)
