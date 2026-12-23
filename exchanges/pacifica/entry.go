package pacifica

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func get(path string, cost float64, account bool) *banexg.Entry {
	e := &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: cost}
	if account {
		e.More = map[string]interface{}{moreAccount: true}
	}
	return e
}

// post declares a signed endpoint; opType is the `type` of the signature header.
func post(path, opType string, cost float64) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "POST", Cost: cost, More: map[string]interface{}{moreType: opType}}
}

func New(options map[string]interface{}) (*Pacifica, *errs.Error) {
	// 100 credits per minute for an unidentified IP, 300 with an API Config Key: one credit per request.
	rateLimit := int64(600)
	if utils.GetMapVal(options, OptApiConfigKey, "") != "" {
		rateLimit = 200
	}
	exg := &Pacifica{
		markSyms: map[string]bool{},
		Exchange: &banexg.Exchange{
			ExgInfo:    &banexg.ExgInfo{ID: "pacifica", Name: "Pacifica", Countries: []string{"US"}},
			RateLimit:  rateLimit,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{HostRest: "https://test-api.pacifica.fi/api/v1", HostWs: "wss://test-ws.pacifica.fi/ws"},
				Prod: map[string]string{HostRest: "https://api.pacifica.fi/api/v1", HostWs: "wss://ws.pacifica.fi/ws"},
				Www:  "https://www.pacifica.fi",
				Doc:  []string{"https://docs.pacifica.fi/api-documentation/api"},
				Fees: "https://docs.pacifica.fi/trading-on-pacifica/trading-fees",
			},
			// tier 1 of the public fee table; the account's real rates are returned by GET /account
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "get", Taker: 0.0004, Maker: 0.00015, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0004, Maker: 0.00015, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetInfo:         get("info", 1, false),
				MethodGetPrices:       get("info/prices", 1, false),
				MethodGetKline:        get("kline", 3, false),
				MethodGetMarkKline:    get("kline/mark", 3, false),
				MethodGetBook:         get("book", 1, false),
				MethodGetFundingRates: get("funding_rate/history", 1, false),

				MethodGetAccount:      get("account", 1, true),
				MethodGetSettings:     get("account/settings", 1, true),
				MethodGetPositions:    get("positions", 1, true),
				MethodGetTrades:       get("trades/history", 3, true),
				MethodGetFundingPaid:  get("funding/history", 1, true),
				MethodGetOpenOrders:   get("orders", 1, true),
				MethodGetOrderHistory: get("orders/history", 3, true),
				MethodGetOrderById:    get("orders/history_by_id", 1, false),

				MethodCreateOrder:  post("orders/create", "create_order", 1),
				MethodCreateMarket: post("orders/create_market", "create_market_order", 1),
				MethodCreateStop:   post("orders/stop/create", "create_stop_order", 1),
				MethodCancelOrder:  post("orders/cancel", "cancel_order", 0.5),
				MethodCancelStop:   post("orders/stop/cancel", "cancel_stop_order", 0.5),
				MethodEditOrder:    post("orders/edit", "edit_order", 1),
				MethodSetLeverage:  post("account/leverage", "update_leverage", 1),
				MethodSetMargin:    post("account/margin", "update_margin_mode", 1),
			},
			Has: map[string]map[string]int{ // exceptions to what the adapter implements
				banexg.MarketSpot: {
					banexg.ApiFetchAccountPositions: banexg.HasFail,
					banexg.ApiFetchPositions:        banexg.HasFail,
					banexg.ApiSetLeverage:           banexg.HasFail,
					banexg.ApiCalcMaintMargin:       banexg.HasFail,
					banexg.ApiWatchMarkPrices:       banexg.HasFail,
					banexg.ApiWatchPositions:        banexg.HasFail,
				},
			},
			// reads need only the account address (ApiKey); signing needs the private key (Secret)
			CredKeys: map[string]bool{"Secret": true, "ApiKey": false}, // base58 key, maybe an agent wallet; ApiKey = account address
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: OptApiConfigKey, Doc: "API Config Key (PF-API-KEY) that raises the REST rate limit, per account entry or top level"},
					{Key: banexg.OptRecvWindow, Doc: "signature expiry window in ms, default 5000"},
				},
				Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
					{Key: banexg.ParamClientOrderId, Doc: "full UUID"},
					{Key: banexg.ParamTimeInForce, Doc: "GTC, IOC, PO or TOB"},
					{Key: banexg.ParamSlippage, Doc: "market orders, default 0.005"},
					{Key: banexg.ParamTriggerBy, Doc: "last (default), mark or mid"},
				}},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = banexg.WsEach(func(_ *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return map[string]interface{}{"method": method, "params": subscription(key)}, nil
	})
	exg.WsPing = &banexg.WsPing{Every: time.Duration(wsPingPeriod) * time.Millisecond, Msg: func(*banexg.WsClient) interface{} { return []byte(`{"method":"ping"}`) }}
	exg.ClockRejects = []string{`signature_expired`, `signature expired`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

// Pacifica has a perpetual market per symbol plus a spot book (SOL-USDC); the full derivatives bundle is
// implemented, so is every optional capability that has an endpoint.
var (
	_ banexg.SpotExchange          = (*Pacifica)(nil)
	_ banexg.OrderEditor           = (*Pacifica)(nil)
	_ banexg.PositionFetcher       = (*Pacifica)(nil)
	_ banexg.IncomeFetcher         = (*Pacifica)(nil)
	_ banexg.PositionWatcher       = (*Pacifica)(nil)
	_ banexg.LeverageManager       = (*Pacifica)(nil)
	_ banexg.FundingFetcher        = (*Pacifica)(nil)
	_ banexg.MarkPriceWatcher      = (*Pacifica)(nil)
	_ banexg.MyTradesFetcher       = (*Pacifica)(nil)
	_ banexg.MarginModeSetter      = (*Pacifica)(nil)
	_ banexg.ClientOrderCapability = (*Pacifica)(nil)
	_ banexg.OrderEventCapability  = (*Pacifica)(nil)
)
