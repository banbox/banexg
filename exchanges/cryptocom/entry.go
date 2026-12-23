package cryptocom

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// pub declares a public endpoint: GET with query parameters. cost is in units of Exchange.RateLimit.
func pub(path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: cost}
}

// trade declares a signed endpoint that places, changes or cancels orders: POST with the request, its signature and
// its params as a JSON body. priv is the read-only kind.
func trade(path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "POST", Cost: cost, Auth: true}
}

func priv(path string, cost float64) *banexg.Entry {
	api := trade(path, cost)
	api.Safe = true
	return api
}

func New(options map[string]interface{}) (*Cryptocom, *errs.Error) {
	exg := &Cryptocom{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "cryptocom",
				Name:      "Crypto.com Exchange",
				Countries: []string{"SG"},
			},
			// private methods allow 3 requests per 100ms each (cost 4 = 40ms), order entry 15 per 100ms (cost 1),
			// get-trades and get-order-history 1 per second (cost 100); public methods allow 100 per second.
			RateLimit:  10,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostRest:     "https://api.crypto.com/exchange/v1",
					HostWsMarket: "wss://stream.crypto.com/exchange/v1/market",
					HostWsUser:   "wss://stream.crypto.com/exchange/v1/user",
				},
				Test: map[string]string{
					HostRest:     "https://uat-api.3ona.co/exchange/v1",
					HostWsMarket: "wss://uat-stream.3ona.co/exchange/v1/market",
					HostWsUser:   "wss://uat-stream.3ona.co/exchange/v1/user",
				},
				Www:  "https://crypto.com/exchange",
				Doc:  []string{"https://exchange-docs.crypto.com/exchange/v1/rest-ws/index.html"},
				Fees: "https://crypto.com/exchange/document/fees-limits",
			},
			// Defaults are the base tier rates of ccxt's fee table (spot 0.25% / 0.5%); the real rate depends
			// on the 30 day volume and is served by private/get-fee-rate (not wrapped).
			Fees: &banexg.ExgFee{
				Main: &banexg.TradeFee{FeeSide: "get", Taker: 0.005, Maker: 0.0025, Percentage: true},
				// Linear rates are unverified placeholders
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0001, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetInstruments:  pub("public/get-instruments", 1),
				MethodGetTickers:      pub("public/get-tickers", 1),
				MethodGetBook:         pub("public/get-book", 1),
				MethodGetCandles:      pub("public/get-candlestick", 1),
				MethodGetValuations:   pub("public/get-valuations", 1),
				MethodUserBalance:     priv("private/user-balance", 4),
				MethodGetPositions:    priv("private/get-positions", 4),
				MethodCreateOrder:     trade("private/create-order", 1),
				MethodCancelOrder:     trade("private/cancel-order", 1),
				MethodAmendOrder:      trade("private/amend-order", 4),
				MethodGetOrderDetail:  priv("private/get-order-detail", 2),
				MethodGetOpenOrders:   priv("private/get-open-orders", 4),
				MethodGetOrderHistory: priv("private/get-order-history", 100),
				MethodGetTrades:       priv("private/get-trades", 100),
				MethodAdvCreateOrder:  trade("private/advanced/create-order", 1),
				MethodAdvCancelOrder:  trade("private/advanced/cancel-order", 1),
				MethodAdvOrderDetail:  priv("private/advanced/get-order-detail", 4),
				MethodAdvOpenOrders:   priv("private/advanced/get-open-orders", 4),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiWatchMarkPrices:       banexg.HasFail,
				},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{
				banexg.ApiCreateOrder: {{Key: banexg.ParamCost, Doc: "market buy: quote amount to spend instead of a base size"}},
				banexg.ApiCancelOrder: {{Key: banexg.ParamAlgoOrder, Doc: "true: the id is a trigger order of the advanced API"}},
				banexg.ApiFetchOrder:  {{Key: banexg.ParamAlgoOrder, Doc: "true: the id is a trigger order of the advanced API"}},
			}},
		},
	}
	exg.Auth, exg.Unwrap = exg.auth, unwrap
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsDecode = banexg.DecodeWsMap
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.ClockRejects = []string{`"code":40102`, `invalid_nonce`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.SpotExchange     = (*Cryptocom)(nil)
	_ banexg.OrderEditor      = (*Cryptocom)(nil)
	_ banexg.PositionFetcher  = (*Cryptocom)(nil)
	_ banexg.FundingFetcher   = (*Cryptocom)(nil)
	_ banexg.MarkPriceWatcher = (*Cryptocom)(nil)
	_ banexg.MyTradesFetcher  = (*Cryptocom)(nil)
)
