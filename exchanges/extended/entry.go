package extended

import (
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Extended is the Extended (formerly X10) perpetual DEX adapter. Credentials: ApiKey = API key of the
// sub-account (X-Api-Key header), Secret = Stark private key of the sub-account (hex), UID = vault (position id)
// of the sub-account, optional (read from the account info when empty). Orders are signed with the Stark key.
type Extended struct {
	*banexg.Exchange
	accts     utils.Cache[*acct] // by account name
	domain    *Domain
	domainMu  sync.Mutex
	feeds     sync.Map // ws out channel key: *feed
	bookState sync.Map // ws client key: *bookState
}

func New(options map[string]interface{}) (*Extended, *errs.Error) {
	name := "Extended"
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		name += "-test" // markets are cached globally by exchange name
	}
	api := func(path, method string, cost float64, auth, risky bool) *banexg.Entry {
		e := &banexg.Entry{Path: apiPrefix + path, Host: HostApi, Method: method, Cost: cost, Risky: risky}
		if auth {
			e.More = map[string]interface{}{"auth": true}
		}
		return e
	}
	exg := &Extended{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "extended", Name: name, Countries: []string{"US"}},
			// 1000 requests/min per IP
			RateLimit:  60,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{HostApi: "https://api.starknet.sepolia.extended.exchange", HostWs: "wss://api.starknet.sepolia.extended.exchange"},
				Prod: map[string]string{HostApi: "https://api.starknet.extended.exchange", HostWs: "wss://api.starknet.extended.exchange"},
				Www:  "https://extended.exchange",
				Doc:  []string{"https://api.docs.extended.exchange"},
				Fees: "https://docs.extended.exchange/extended-resources/trading/trading-fees",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "quote", Taker: 0.00035, Maker: 0, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.00035, Maker: 0, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodMarkets:    api("info/markets", "GET", 2, false, false),
				MethodStarknet:   api("info/starknet", "GET", 1, false, false),
				MethodBook:       api("info/markets/{market}/orderbook", "GET", 1, false, false),
				MethodCandles:    api("info/candles/{market}/{candleType}", "GET", 1, false, false),
				MethodFunding:    api("info/{market}/funding", "GET", 1, false, false),
				MethodAccount:    api("user/account/info", "GET", 1, true, false),
				MethodBalance:    api("user/balance", "GET", 1, true, false),
				MethodPositions:  api("user/positions", "GET", 1, true, false),
				MethodOpenOrders: api("user/orders", "GET", 1, true, false),
				MethodOrderHist:  api("user/orders/history", "GET", 1, true, false),
				MethodOrderByID:  api("user/orders/{id}", "GET", 1, true, false),
				MethodOrderByExt: api("user/orders/external/{externalId}", "GET", 1, true, false),
				MethodMyTrades:   api("user/trades", "GET", 1, true, false),
				MethodCreate:     api("user/order", "POST", 1, true, true),
				MethodCreateRfq:  api("user/order/rfq", "POST", 1, true, true),
				MethodCancelByID: api("user/order/{id}", "DELETE", 1, true, true),
				MethodCancelExt:  api("user/order", "DELETE", 1, true, true),
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "UID": false},
			Spec:     spec,
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsDial = exg.wsDial()
	// InvalidOrderExpiration: the order expiry is computed from the host clock. https://api.docs.extended.exchange/
	exg.ClockRejects = []string{`"code":1135`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

func (e *Extended) Init() *errs.Error {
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
	e.MapBodyError = mapBodyError
	return nil
}

// Capability assertions. Leverage management, the income ledger and candle streams are not implemented, so the
// adapter is a TradingVenue with the optional interfaces below rather than a full derivatives exchange.
var (
	_ banexg.Venue            = (*Extended)(nil)
	_ banexg.TradingVenue     = (*Extended)(nil)
	_ banexg.OrderEditor      = (*Extended)(nil)
	_ banexg.OrderBookWatcher = (*Extended)(nil)
	_ banexg.TradeWatcher     = (*Extended)(nil)
	_ banexg.MyTradeWatcher   = (*Extended)(nil)
	_ banexg.BalanceWatcher   = (*Extended)(nil)
	_ banexg.PositionWatcher  = (*Extended)(nil)
	_ banexg.MarkPriceWatcher = (*Extended)(nil)
	_ banexg.PositionFetcher  = (*Extended)(nil)
	_ banexg.FundingFetcher   = (*Extended)(nil)
	_ banexg.MyTradesFetcher  = (*Extended)(nil)
)

var _ banexg.AccountAccessFetcher = (*Extended)(nil)
