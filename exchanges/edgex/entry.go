package edgex

import (
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

// Edgex is the edgeX V2 perpetual DEX adapter (USDC margined linear perpetuals, incl. stock and FX perps).
// Credentials per account: ApiKey, ApiSecret (HMAC secret), Password (API passphrase), UID (account id) and
// SignerKey (the L2 signer private key, needed to place orders). Public data needs no credentials.
type Edgex struct {
	*banexg.Exchange
	wallets onchain.Wallets
	books   sync.Map // depth channel: *bookState
}

func New(options map[string]interface{}) (*Edgex, *errs.Error) {
	exg := &Edgex{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "edgex", Name: "Edgex", Countries: []string{"SG"}},
			// the limits are not published; 10 requests per second is conservative
			RateLimit:  100,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				// edgeX documents no public testnet
				Prod: map[string]string{
					HostRest: "https://edgex-prod-v2.edgex.exchange",
					HostWs:   "wss://edgex-quote-prod-v2.edgex.exchange",
				},
				Www:  "https://pro.edgex.exchange",
				Doc:  []string{"https://edgex-1.gitbook.io/edgex-documentation/api-v2"},
				Fees: "https://edgex-1.gitbook.io/edgex-documentation/trading/trading-fees",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "quote", Taker: 0.00045, Maker: 0.0004, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.00045, Maker: 0.0004, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodMeta:         pub("api/v2/public/meta/getMetaData", 5, 3600),
				MethodTicker:       pub("api/v2/public/quote/getTicker", 1, 0),
				MethodDepth:        pub("api/v2/public/quote/getDepth", 1, 0),
				MethodKline:        pub("api/v2/public/quote/getKline", 1, 0),
				MethodFundingLast:  pub("api/v2/public/funding/getLatestFundingRate", 1, 0),
				MethodFundingPage:  pub("api/v2/public/funding/getFundingRatePage", 1, 0),
				MethodAccountAsset: priv("api/v2/private/account/getAccountAsset", "GET", 2, false),
				MethodCreateOrder:  priv("api/v2/private/order/createOrder", "POST", 1, true),
				MethodCancelByID:   priv("api/v2/private/order/cancelOrderById", "POST", 1, true),
				MethodCancelByCid:  priv("api/v2/private/order/cancelOrderByClientOrderId", "POST", 1, true),
				MethodOrderByID:    priv("api/v2/private/order/getOrderById", "GET", 2, false),
				MethodOrderByCid:   priv("api/v2/private/order/getOrderByClientOrderId", "GET", 2, false),
				MethodActiveOrders: priv("api/v2/private/order/getActiveOrderPage", "GET", 2, false),
				MethodHistOrders:   priv("api/v2/private/order/getHistoryOrderPage", "GET", 2, false),
				MethodFills:        priv("api/v2/private/order/getHistoryOrderFillTransactionPage", "GET", 2, false),
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "Password": true, "UID": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{{Key: OptSignerKey, Doc: "L2 signer private key (per account entry or top level), needed to place orders", Required: true}},
				Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
					{Key: banexg.ParamGoodTillDate, Doc: "order expiry, default 22 days ahead"},
				}},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.OnWsReCon = makeHandleWsReCon(exg)
	exg.WsSubMsgs = exg.subMsgs
	exg.WsDial = exg.wsDial()
	exg.WsPing = &banexg.WsPing{Every: 20 * time.Second, OnFrame: func(data []byte) (interface{}, bool) {
		if t, ok := pingTime(data); ok {
			return []byte(`{"type":"pong","time":"` + t + `"}`), true
		}
		return nil, false
	}}
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "api/v2/public/meta/getServerTime", Host: HostRest, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`invalid timestamp`, `invalid_timestamp`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

func pub(path string, cost float64, cacheSecs int) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: "GET", Cost: cost, CacheSecs: cacheSecs}
}

func priv(path, method string, cost float64, risky bool) *banexg.Entry {
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: cost, Risky: risky, More: map[string]interface{}{"auth": true}}
}

func (e *Edgex) Init() *errs.Error {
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

// wallet returns the L2 signer wallet of an account.
func (e *Edgex) wallet(accName string) (*onchain.Wallet, *errs.Error) {
	acc, err := e.GetAccount(accName)
	if err != nil {
		return nil, err
	}
	key, _ := e.AccountOpt(acc.Name, OptSignerKey).(string)
	if key == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "edgex needs the L2 signer private key (%s) to place orders", OptSignerKey)
	}
	return e.wallets.Of(key)
}

// Capability assertions: no balance stream, mark price stream or leverage manager is implemented, so the
// adapter is a TradingVenue with the optional interfaces below rather than a full derivatives exchange.
var (
	_ banexg.Venue            = (*Edgex)(nil)
	_ banexg.TradingVenue     = (*Edgex)(nil)
	_ banexg.OrderBookWatcher = (*Edgex)(nil)
	_ banexg.OHLCVWatcher     = (*Edgex)(nil)
	_ banexg.TradeWatcher     = (*Edgex)(nil)
	_ banexg.MyTradeWatcher   = (*Edgex)(nil)
	_ banexg.PositionWatcher  = (*Edgex)(nil)
	_ banexg.PositionFetcher  = (*Edgex)(nil)
	_ banexg.FundingFetcher   = (*Edgex)(nil)
	_ banexg.MyTradesFetcher  = (*Edgex)(nil)
)

var (
	_ banexg.ClientOrderCapability = (*Edgex)(nil)
	_ banexg.OrderEventCapability  = (*Edgex)(nil)
)

var _ banexg.AccountAccessFetcher = (*Edgex)(nil)
