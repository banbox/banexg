package oanda

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func hosts(rest, stream string) map[string]string {
	return map[string]string{HostRest: rest, HostStream: stream}
}

// api declares an authenticated endpoint. cost is the rate limiter weight (RateLimit ms per unit).
func api(host, method, path string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: host, Method: method, Cost: cost, Auth: true}
}

const acc = "v3/accounts/{accountID}/"

func New(options map[string]interface{}) (*Oanda, *errs.Error) {
	exg := &Oanda{
		balWatch:  make(map[string]bool),
		priceSyms: make(map[string]map[string]int),
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:   "oanda",
				Name: "OANDA",
				// Forex trades 24x5: closed from Friday 17:00 to Sunday 17:00 New York, plus a few holidays.
				NoHoliday: false,
				FullDay:   true,
			},
			RateLimit:  10, // 120 requests per second per IP
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: hosts("https://api-fxtrade.oanda.com", "https://stream-fxtrade.oanda.com"),
				Test: hosts("https://api-fxpractice.oanda.com", "https://stream-fxpractice.oanda.com"),
				Www:  "https://www.oanda.com",
				Doc:  []string{"https://developer.oanda.com/rest-live-v20/introduction/"},
			},
			// Trading cost is the spread; OANDA charges commission only on some account types (Market.Info).
			Fees: &banexg.ExgFee{Main: &banexg.TradeFee{FeeSide: "quote", Percentage: true}},
			Apis: map[string]*banexg.Entry{
				MethodAccounts:      api(HostRest, "GET", "v3/accounts", 20), // 5 req/s
				MethodSummary:       api(HostRest, "GET", acc+"summary", 1),
				MethodInstruments:   api(HostRest, "GET", acc+"instruments", 4), // 30 req/s
				MethodPricing:       api(HostRest, "GET", acc+"pricing", 1),
				MethodCandles:       api(HostRest, "GET", acc+"instruments/{instrument}/candles", 1),
				MethodOpenPositions: api(HostRest, "GET", acc+"openPositions", 1),
				MethodPostOrder:     api(HostRest, "POST", acc+"orders", 1),
				MethodGetOrders:     api(HostRest, "GET", acc+"orders", 1),
				MethodPendingOrders: api(HostRest, "GET", acc+"pendingOrders", 1),
				MethodGetOrder:      api(HostRest, "GET", acc+"orders/{orderSpecifier}", 1),
				MethodPutOrder:      api(HostRest, "PUT", acc+"orders/{orderSpecifier}", 1),
				MethodCancelOrder:   api(HostRest, "PUT", acc+"orders/{orderSpecifier}/cancel", 1),
				MethodTransactions:  api(HostRest, "GET", acc+"transactions", 1),
				MethodTxIdRange:     api(HostRest, "GET", acc+"transactions/idrange", 4),
				MethodTxSinceId:     api(HostRest, "GET", acc+"transactions/sinceid", 1),
				MethodTxGet:         api(HostRest, "GET", acc+"transactions/{transactionID}", 1),
				MethodPricingStream: api(HostStream, "GET", acc+"pricing/stream", 1),
				MethodTxStream:      api(HostStream, "GET", acc+"transactions/stream", 1),
			},
			CredKeys: map[string]bool{"ApiKey": true}, // UID (account id) is discovered when it is the only account
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{{Key: banexg.OptUID, Doc: "account id; optional when the token has one account"}},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiCreateOrder: {
						{Key: ParamPositionFill, Doc: "OPEN_ONLY, REDUCE_FIRST, REDUCE_ONLY or DEFAULT"},
						{Key: "triggerCondition", Doc: "native form of triggerBy: DEFAULT, INVERSE, BID, ASK, MID"},
						{Key: banexg.ParamPositionId, Doc: "trade id a take profit / stop / trailing stop order protects"},
					},
					banexg.ApiFetchOHLCV: {{Key: banexg.ParamPriceType, Doc: "mid (default), bid or ask"}},
				},
			},
		},
	}
	exg.Auth = auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.WsDial, exg.WsDecode, exg.WsMaxConns = exg.dialStream, decodeStream, 1
	exg.OnWsMsg = exg.handleWsMsg
	exg.OnWsReCon = func(*banexg.WsClient, int) *errs.Error { return nil } // streams reconnect and catch up themselves
	exg.WsReplayFn = exg.replayHandles()
	exg.Self = exg
	err := exg.Init()
	exg.MarketsKey = exg.AccountMarketsKey() // /accounts/{id}/instruments: the instruments depend on the account
	return exg, err
}

var _ banexg.TradingVenue = (*Oanda)(nil)

var (
	_ banexg.BalanceWatcher   = (*Oanda)(nil)
	_ banexg.IncomeFetcher    = (*Oanda)(nil)
	_ banexg.MyTradeWatcher   = (*Oanda)(nil)
	_ banexg.OrderBookWatcher = (*Oanda)(nil)
	_ banexg.OrderEditor      = (*Oanda)(nil)
	_ banexg.PositionFetcher  = (*Oanda)(nil)
)
