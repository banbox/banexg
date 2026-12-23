package grvt

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

// Grvt is the GRVT perpetual DEX adapter. Credentials: ApiKey = API key (session login),
// Secret = the private key that signs orders, UID = trading sub account id.
type Grvt struct {
	*banexg.Exchange
	wallets  onchain.Wallets
	sessions utils.Cache[*session] // by account name
}

func New(options map[string]interface{}) (*Grvt, *errs.Error) {
	name := "Grvt"
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		name += "-test" // markets are cached globally by exchange name
	}
	exg := &Grvt{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "grvt", Name: name, Countries: []string{"SG"}},
			// GRVT rate limits are per endpoint and tier; 10 requests per second is safe for all of them
			RateLimit:  100,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{
					HostEdge: "https://edge.testnet.grvt.io", HostTrades: "https://trades.testnet.grvt.io",
					HostMarket:   "https://market-data.testnet.grvt.io",
					HostWsTrades: "wss://trades.testnet.grvt.io/ws/full", HostWsMarket: "wss://market-data.testnet.grvt.io/ws/full",
				},
				Prod: map[string]string{
					HostEdge: "https://edge.grvt.io", HostTrades: "https://trades.grvt.io",
					HostMarket:   "https://market-data.grvt.io",
					HostWsTrades: "wss://trades.grvt.io/ws/full", HostWsMarket: "wss://market-data.grvt.io/ws/full",
				},
				Www:  "https://grvt.io",
				Doc:  []string{"https://api-docs.grvt.io"},
				Fees: "https://help.grvt.io/en/articles/9253350-trading-fees",
			},
			Fees: &banexg.ExgFee{
				Main:   &banexg.TradeFee{FeeSide: "quote", Taker: 0.00045, Maker: 0, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.00045, Maker: 0, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodInstruments:  {Path: "full/v1/all_instruments", Host: HostMarket, Method: "POST", Cost: 5, CacheSecs: 60},
				MethodTicker:       {Path: "full/v1/ticker", Host: HostMarket, Method: "POST", Cost: 1},
				MethodBook:         {Path: "full/v1/book", Host: HostMarket, Method: "POST", Cost: 1},
				MethodKline:        {Path: "full/v1/kline", Host: HostMarket, Method: "POST", Cost: 1},
				MethodFunding:      {Path: "full/v1/funding", Host: HostMarket, Method: "POST", Cost: 1},
				MethodTrades:       {Path: "full/v1/trade", Host: HostMarket, Method: "POST", Cost: 1},
				MethodCreateOrder:  {Path: "full/v1/create_order", Host: HostTrades, Method: "POST", Cost: 1, Auth: true},
				MethodCancelOrder:  {Path: "full/v1/cancel_order", Host: HostTrades, Method: "POST", Cost: 1, Auth: true},
				MethodGetOrder:     {Path: "full/v1/order", Host: HostTrades, Method: "POST", Cost: 1, Auth: true, Safe: true},
				MethodOpenOrders:   {Path: "full/v1/open_orders", Host: HostTrades, Method: "POST", Cost: 2, Auth: true, Safe: true},
				MethodOrderHistory: {Path: "full/v1/order_history", Host: HostTrades, Method: "POST", Cost: 2, Auth: true, Safe: true},
				MethodFillHistory:  {Path: "full/v1/fill_history", Host: HostTrades, Method: "POST", Cost: 2, Auth: true, Safe: true},
				MethodPositions:    {Path: "full/v1/positions", Host: HostTrades, Method: "POST", Cost: 2, Auth: true, Safe: true},
				MethodAccountSum:   {Path: "full/v1/account_summary", Host: HostTrades, Method: "POST", Cost: 2, Auth: true, Safe: true},
			},
			CredKeys: map[string]bool{"ApiKey": true, "Secret": true, "UID": true},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiCreateOrder: {
				{Key: banexg.ParamClientOrderId, Doc: "unsigned 64 bit integer, random in [2^63, 2^64) when absent"},
			}}},
		},
	}
	exg.Auth = exg.auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = banexg.WsEach(func(client *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return wsRequest(client, key, method), nil
	})
	exg.WsDial = exg.wsDial()
	exg.WsPing = &banexg.WsPing{Every: 20 * time.Second} // WebSocket ping frames
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "time", Host: HostMarket, Method: "GET", Cost: 1}
	exg.ClockRejects = []string{`signature has expired`}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

func (e *Grvt) Init() *errs.Error {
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

func (e *Grvt) chainID() int {
	if e.Hosts.TestNet {
		return chainIDTest
	}
	return chainIDMain
}

func (e *Grvt) wallet(secret string) (*onchain.Wallet, *errs.Error) { return e.wallets.Of(secret) }

// Capability assertions: GRVT has no balance stream, mark price stream or leverage query, so it is
// not a full derivatives exchange; every optional interface below is implemented.
var (
	_ banexg.Venue            = (*Grvt)(nil)
	_ banexg.TradingVenue     = (*Grvt)(nil)
	_ banexg.OrderBookWatcher = (*Grvt)(nil)
	_ banexg.OHLCVWatcher     = (*Grvt)(nil)
	_ banexg.TradeWatcher     = (*Grvt)(nil)
	_ banexg.MyTradeWatcher   = (*Grvt)(nil)
	_ banexg.PositionWatcher  = (*Grvt)(nil)
	_ banexg.PositionFetcher  = (*Grvt)(nil)
	_ banexg.FundingFetcher   = (*Grvt)(nil)
)

var (
	_ banexg.ClientOrderCapability = (*Grvt)(nil)
	_ banexg.MyTradesFetcher       = (*Grvt)(nil)
)

var _ banexg.AccountAccessFetcher = (*Grvt)(nil)
