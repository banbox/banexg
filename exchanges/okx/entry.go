package okx

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func okxHosts(rest, ws string) map[string]string {
	return map[string]string{
		HostPublic:     "https://" + rest + "/api/v5",
		HostPrivate:    "https://" + rest + "/api/v5",
		HostWsPublic:   "wss://" + ws + "/ws/v5/public",
		HostWsPrivate:  "wss://" + ws + "/ws/v5/private",
		HostWsBusiness: "wss://" + ws + "/ws/v5/business",
	}
}

func New(options map[string]interface{}) (*OKX, *errs.Error) {
	exg := &OKX{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "okx",
				Name:      "OKX",
				Countries: []string{"SC"},
			},
			RateLimit:  20,
			Options:    options,
			TimeFrames: timeFrameMap,
			Spec:       venueSpec,
			Hosts: &banexg.ExgHosts{
				// Env "test" is OKX Demo Trading: same REST host plus the x-simulated-trading header
				Test:     okxHosts("www.okx.com", "wspap.okx.com"),
				TestKind: banexg.TestKindHeader,
				Prod:     okxHosts("www.okx.com", "ws.okx.com"),
				// accounts registered on my.okx.com (EEA) or app.okx.com (US/AU) must use their own domain
				Variants: map[string]map[string]string{
					"eea":      okxHosts("eea.okx.com", "wseea.okx.com"),
					"eea-test": okxHosts("eea.okx.com", "wseeapap.okx.com"),
					"us":       okxHosts("us.okx.com", "wsus.okx.com"),
					"us-test":  okxHosts("us.okx.com", "wsuspap.okx.com"),
				},
				Www: "https://www.okx.com",
				Doc: []string{
					"https://www.okx.com/docs-v5/",
				},
				Fees: "https://www.okx.com/fees",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "get", Taker: 0.001, Maker: 0.0008, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0002, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodPublicGetInstruments:             {Path: "public/instruments", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetTicker:                  {Path: "market/ticker", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetTickers:                 {Path: "market/tickers", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetBooks:                   {Path: "market/books", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetBooksFull:               {Path: "market/books-full", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetCandles:                 {Path: "market/candles", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetHistoryCandles:          {Path: "market/history-candles", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetMarkPriceCandles:        {Path: "market/mark-price-candles", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetHistoryMarkPriceCandles: {Path: "market/history-mark-price-candles", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetIndexCandles:            {Path: "market/index-candles", Host: HostPublic, Method: "GET", Cost: 5},
				MethodMarketGetHistoryIndexCandles:     {Path: "market/history-index-candles", Host: HostPublic, Method: "GET", Cost: 5},
				MethodPublicGetUnderlying:              {Path: "public/underlying", Host: HostPublic, Method: "GET", Cost: 5},
				MethodPublicGetOptSummary:              {Path: "public/opt-summary", Host: HostPublic, Method: "GET", Cost: 5},
				MethodPublicGetFundingRate:             {Path: "public/funding-rate", Host: HostPublic, Method: "GET", Cost: 5},
				MethodPublicGetFundingRateHistory:      {Path: "public/funding-rate-history", Host: HostPublic, Method: "GET", Cost: 5},
				MethodPublicGetPositionTiers:           {Path: "public/position-tiers", Host: HostPublic, Method: "GET", Cost: 5},
				MethodAccountGetBalance:                {Path: "account/balance", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountGetConfig:                 {Path: "account/config", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountGetBills:                  {Path: "account/bills", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountGetBillsArchive:           {Path: "account/bills-archive", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountGetPositions:              {Path: "account/positions", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountGetLeverageInfo:           {Path: "account/leverage-info", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountGetPositionTiers:          {Path: "account/position-tiers", Host: HostPrivate, Method: "GET", Cost: 5},
				MethodAccountSetLeverage:               {Path: "account/set-leverage", Host: HostPrivate, Method: "POST", Cost: 5},
				MethodAccountSetPositionMode:           {Path: "account/set-position-mode", Host: HostPrivate, Method: "POST", Cost: 5},
				MethodTradePostOrder:                   {Path: "trade/order", Host: HostPrivate, Method: "POST", Cost: 1},
				MethodTradePostOrderAlgo:               {Path: "trade/order-algo", Host: HostPrivate, Method: "POST", Cost: 1},
				MethodTradePostCancelOrder:             {Path: "trade/cancel-order", Host: HostPrivate, Method: "POST", Cost: 1},
				MethodTradePostCancelAlgos:             {Path: "trade/cancel-algos", Host: HostPrivate, Method: "POST", Cost: 1},
				MethodTradePostAmendOrder:              {Path: "trade/amend-order", Host: HostPrivate, Method: "POST", Cost: 1},
				MethodTradePostAmendAlgos:              {Path: "trade/amend-algos", Host: HostPrivate, Method: "POST", Cost: 1},
				MethodTradeGetOrder:                    {Path: "trade/order", Host: HostPrivate, Method: "GET", Cost: 1},
				MethodTradeGetOrderAlgo:                {Path: "trade/order-algo", Host: HostPrivate, Method: "GET", Cost: 1},
				MethodTradeGetOrdersPending:            {Path: "trade/orders-pending", Host: HostPrivate, Method: "GET", Cost: 1},
				MethodTradeGetOrdersAlgoPending:        {Path: "trade/orders-algo-pending", Host: HostPrivate, Method: "GET", Cost: 1},
				MethodTradeGetOrdersHistory:            {Path: "trade/orders-history", Host: HostPrivate, Method: "GET", Cost: 1},
				MethodTradeGetOrdersHistoryArchive:     {Path: "trade/orders-history-archive", Host: HostPrivate, Method: "GET", Cost: 1},
				MethodTradeGetOrdersAlgoHistory:        {Path: "trade/orders-algo-history", Host: HostPrivate, Method: "GET", Cost: 1},
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {banexg.ApiFetchPositions: banexg.HasFail},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "Password": true},
		},
	}
	exg.Auth, exg.Unwrap = makeAuth(exg), unwrap
	for _, api := range exg.Apis {
		api.Auth = api.Host == HostPrivate // non-GET ones become Risky in Init
	}
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = wsSubMsgs
	exg.WsAuth = &banexg.WsAuth{Login: exg.wsLogin, Ack: wsLoginAck}
	exg.WsPing = &banexg.WsPing{Every: 20 * time.Second, Msg: func(*banexg.WsClient) interface{} { return []byte("ping") }} // OKX needs a ping within 30s
	exg.PositionModes = positionModeCaps
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "public/time", Host: HostPublic, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`"code":"50102"`, `"code":"50112"`, `timestamp request expired`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.SpotExchange     = (*OKX)(nil)
	_ banexg.OrderEditor      = (*OKX)(nil)
	_ banexg.PositionFetcher  = (*OKX)(nil)
	_ banexg.IncomeFetcher    = (*OKX)(nil)
	_ banexg.PositionWatcher  = (*OKX)(nil)
	_ banexg.LeverageManager  = (*OKX)(nil)
	_ banexg.FundingFetcher   = (*OKX)(nil)
	_ banexg.MarkPriceWatcher = (*OKX)(nil)
)
var _ banexg.GreeksFetcher = (*OKX)(nil)

var (
	_ banexg.AccountConfigWatcher = (*OKX)(nil)
	_ banexg.MarginModeSetter     = (*OKX)(nil)
	_ banexg.PositionModeFetcher  = (*OKX)(nil)
	_ banexg.PositionModeSetter   = (*OKX)(nil)
)

var _ banexg.AccountAccessFetcher = (*OKX)(nil)
