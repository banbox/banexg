package coinbase

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func pub(path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: 1}
}

// priv declares a CDP-JWT signed endpoint. GET params go to the query string, POST params to the JSON body.
func priv(method, path string) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 1, Auth: true}
}

func hosts(rest string) map[string]string {
	return map[string]string{HostRest: rest, HostWs: "wss://advanced-trade-ws.coinbase.com", HostWsUser: "wss://advanced-trade-ws-user.coinbase.com"}
}

func New(options map[string]interface{}) (*Coinbase, *errs.Error) {
	exg := &Coinbase{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "coinbase",
				Name:      "Coinbase",
				Countries: []string{"US"},
			},
			RateLimit:  100,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Prod: hosts("https://api.coinbase.com/api/v3/brokerage"),
				// The sandbox is static and mocked (accounts and orders only, no auth); it has no websocket.
				Test: hosts("https://api-sandbox.coinbase.com/api/v3/brokerage"),
				Www:  "https://www.coinbase.com",
				Doc:  []string{"https://docs.cdp.coinbase.com/coinbase-app/advanced-trade-apis/overview"},
				Fees: "https://www.coinbase.com/advanced-fees",
			},
			Fees: &banexg.ExgFee{
				// Default (lowest volume) tier; fees depend on the 30-day volume, override with OptFees.
				Main: &banexg.TradeFee{FeeSide: "quote", Taker: 0.012, Maker: 0.006, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetProducts: pub("market/products"),
				MethodGetProduct:  pub("market/products/{product_id}"),
				MethodGetTicker:   pub("market/products/{product_id}/ticker"),
				MethodGetCandles:  pub("market/products/{product_id}/candles"),
				MethodGetBook:     pub("market/product_book"),
				MethodGetAccounts: priv("GET", "accounts"),
				MethodPostOrder:   priv("POST", "orders"),
				MethodEditOrder:   priv("POST", "orders/edit"),
				MethodCancelOrder: priv("POST", "orders/batch_cancel"),
				MethodGetOrder:    priv("GET", "orders/historical/{order_id}"),
				MethodGetOrders:   priv("GET", "orders/historical/batch"),
				MethodGetFills:    priv("GET", "orders/historical/fills"),
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
				{Key: banexg.ParamCost, Doc: "market orders: quote amount instead of a base size"},
				{Key: banexg.ParamGoodTillDate, Doc: "expiry (unix ms) of GTD limit and stop-limit orders"},
				{Key: banexg.ParamTriggerDirection, Doc: "stop-limit direction; default derived from side and stop loss / take profit"},
			}}},
		},
	}
	exg.Auth, exg.Split = auth, split
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = exg.wsRequests
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "time", Host: HostRest, Method: "GET", Cost: 1}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var _ banexg.TradingVenue = (*Coinbase)(nil)

var (
	_ banexg.MyTradeWatcher   = (*Coinbase)(nil)
	_ banexg.OHLCVWatcher     = (*Coinbase)(nil)
	_ banexg.OrderBookWatcher = (*Coinbase)(nil)
	_ banexg.OrderEditor      = (*Coinbase)(nil)
	_ banexg.TradeWatcher     = (*Coinbase)(nil)
)
