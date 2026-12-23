package paradex

import (
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Paradex is the Paradex perpetual DEX (Starknet) adapter. Credentials: Secret = Stark (L2) private key of
// the account or of a registered subkey (hex), UID = address of the Paradex account (optional for a main
// key, required for a subkey).
type Paradex struct {
	*banexg.Exchange
	accts   utils.Cache[*acct]  // by account name
	tokens  utils.Cache[*token] // by account name
	cfgLock sync.Mutex
	chain   string   // starknet chain id, loaded on demand
	wsAuth  sync.Map // ws conn key: bool, connections that sent the auth request
}

func New(options map[string]interface{}) (*Paradex, *errs.Error) {
	name := "Paradex"
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		name += "-test" // markets are cached globally by exchange name
	}
	priv := func(path, method string, cost float64) *banexg.Entry {
		return &banexg.Entry{Path: path, Host: HostApi, Method: method, Cost: cost, Auth: true}
	}
	pub := func(path string, cost float64) *banexg.Entry {
		return &banexg.Entry{Path: path, Host: HostApi, Method: "GET", Cost: cost}
	}
	exg := &Paradex{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "paradex", Name: name, Countries: []string{"US"}},
			// 1500 requests/min per IP for public endpoints, 600/min per account for private GETs
			RateLimit:  40,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{HostApi: "https://api.testnet.paradex.trade/v1", HostApiV2: "https://api.testnet.paradex.trade/v2", HostWs: "wss://ws.api.testnet.paradex.trade/v1"},
				Prod: map[string]string{HostApi: "https://api.prod.paradex.trade/v1", HostApiV2: "https://api.prod.paradex.trade/v2", HostWs: "wss://ws.api.prod.paradex.trade/v1"},
				Www:  "https://paradex.trade",
				Doc:  []string{"https://docs.paradex.trade"},
				Fees: "https://docs.paradex.trade/trading/fees",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "quote", Taker: 0.0002, Maker: 0, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0002, Maker: 0, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodMarkets:        pub("markets", 2),
				MethodSummary:        pub("markets/summary", 2),
				MethodKlines:         pub("markets/klines", 1),
				MethodBook:           pub("orderbook/{market}", 1),
				MethodFundingData:    pub("funding/data", 1),
				MethodSummaryHistory: {Path: "markets/summary/history", Host: HostApiV2, Method: "GET", Cost: 1},
				MethodCreateOrder:    priv("orders", "POST", 1),
				MethodModifyOrder:    priv("orders/{order_id}", "PUT", 1),
				MethodCancelOrder:    priv("orders/{order_id}", "DELETE", 1),
				MethodCancelByCid:    priv("orders/by_client_id/{client_id}", "DELETE", 1),
				MethodGetOrder:       priv("orders/{order_id}", "GET", 4),
				MethodGetByCid:       priv("orders/by_client_id/{client_id}", "GET", 4),
				MethodOpenOrders:     priv("orders", "GET", 4),
				MethodOrderHistory:   priv("orders-history", "GET", 4),
				MethodFills:          priv("fills", "GET", 4),
				MethodPositions:      priv("positions", "GET", 4),
				MethodBalance:        priv("balance", "GET", 4),
				MethodAccount:        priv("account", "GET", 4),
			},
			CredKeys: map[string]bool{"Secret": true, "UID": false},
			Spec:     spec,
		},
	}
	exg.Auth = exg.auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = exg.subMsgs
	exg.WsDecode = decodeWsFrame
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "system/time", Host: HostApi, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`invalid_timestamp`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

func (e *Paradex) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketLinear}
	}
	utils.SetFieldBy(&e.MarketType, e.Options, banexg.OptMarketType, banexg.MarketLinear) // perpetuals only
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapHTTPError
	return nil
}

// Capability assertions: no balance stream, mark price stream or leverage manager is implemented, so the
// adapter is a TradingVenue with the optional interfaces below rather than a full derivatives exchange.
var (
	_ banexg.Venue            = (*Paradex)(nil)
	_ banexg.TradingVenue     = (*Paradex)(nil)
	_ banexg.OrderEditor      = (*Paradex)(nil)
	_ banexg.OrderBookWatcher = (*Paradex)(nil)
	_ banexg.TradeWatcher     = (*Paradex)(nil)
	_ banexg.MyTradeWatcher   = (*Paradex)(nil)
	_ banexg.PositionWatcher  = (*Paradex)(nil)
	_ banexg.PositionFetcher  = (*Paradex)(nil)
	_ banexg.FundingFetcher   = (*Paradex)(nil)
	_ banexg.MyTradesFetcher  = (*Paradex)(nil)
)

var _ banexg.AccountAccessFetcher = (*Paradex)(nil)
