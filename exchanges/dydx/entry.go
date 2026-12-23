package dydx

import (
	"encoding/json"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Dydx is the dYdX v4 (Cosmos appchain) adapter. Reads and streams use the Indexer; orders are signed Cosmos
// transactions broadcast through a validator node REST gateway. Credentials: Secret = private key (32 byte hex) or
// BIP39 mnemonic of the trading wallet, ApiKey = dydx address (read-only access needs only this), UID = subaccount
// number (default 0).
type Dydx struct {
	*banexg.Exchange
	idents  sync.Map // account name: *ident
	books   sync.Map // market id: *bookState
	orders  sync.Map // order uuid: *sentOrder, orders placed by this process
	fills   fillSums
	idLock  sync.Mutex
	txLocks sync.Map // address: *txState
}

func New(options map[string]interface{}) (*Dydx, *errs.Error) {
	name := "dYdX"
	if utils.GetMapVal(options, banexg.OptEnv, "") == "test" {
		name += "-test" // markets are cached globally by exchange name
	}
	pub := func(path string, cost float64) *banexg.Entry {
		return &banexg.Entry{Path: path, Host: HostIndexer, Method: "GET", Cost: cost}
	}
	exg := &Dydx{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{ID: "dydx", Name: name, Countries: []string{"US"}},
			// the Indexer allows 100 requests per 10 seconds per IP
			RateLimit:  100,
			Options:    options,
			TimeFrames: timeFrameMap,
			Hosts: &banexg.ExgHosts{
				Test: map[string]string{HostIndexer: "https://indexer.v4testnet.dydx.exchange/v4", HostWs: "wss://indexer.v4testnet.dydx.exchange/v4/ws",
					HostNode: "https://test-dydx-rest.kingnodes.com"},
				Prod: map[string]string{HostIndexer: "https://indexer.dydx.trade/v4", HostWs: "wss://indexer.dydx.trade/v4/ws",
					HostNode: "https://dydx-rest.publicnode.com"},
				Www:  "https://www.dydx.xyz",
				Doc:  []string{"https://docs.dydx.xyz"},
				Fees: "https://docs.dydx.xyz/concepts/trading/fees",
			},
			Fees: &banexg.ExgFee{
				// base tier; the account tier depends on the 30 day volume
				Main:   &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0001, Percentage: true},
				Linear: &banexg.TradeFee{FeeSide: "quote", Taker: 0.0005, Maker: 0.0001, Percentage: true},
			},
			Apis: map[string]*banexg.Entry{
				MethodMarkets:    pub("perpetualMarkets", 1),
				MethodBook:       pub("orderbooks/perpetualMarket/{ticker}", 1),
				MethodCandles:    pub("candles/perpetualMarkets/{ticker}", 1),
				MethodFunding:    pub("historicalFunding/{ticker}", 1),
				MethodTrades:     pub("trades/perpetualMarket/{ticker}", 1),
				MethodSubaccount: pub("addresses/{address}/subaccountNumber/{subaccount}", 1),
				MethodPositions:  pub("perpetualPositions", 1),
				MethodOrders:     pub("orders", 1),
				MethodOrder:      pub("orders/{orderId}", 1),
				MethodFills:      pub("fills", 1),
				MethodAccount:    {Path: "cosmos/auth/v1beta1/account_info/{address}", Host: HostNode, Method: "GET", Cost: 1},
				MethodLatest:     {Path: "cosmos/base/tendermint/v1beta1/blocks/latest", Host: HostNode, Method: "GET", Cost: 1},
				MethodBroadcast:  {Path: "cosmos/tx/v1beta1/txs", Host: HostNode, Method: "POST", Cost: 1, Risky: true},
			},
			// public data needs none; reading an account needs only ApiKey (its address), signing the Secret
			CredKeys: map[string]bool{"Secret": true},
			Spec:     spec,
		},
	}
	exg.Auth = auth
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.OnWsMsg = makeHandleWsMsg(exg)
	exg.WsSubMsgs = banexg.WsEach(func(_ *banexg.WsClient, method, key string) (interface{}, *errs.Error) {
		return wsRequest(method, key), nil
	})
	exg.WsPing = &banexg.WsPing{Every: wsPingPeriod, Msg: func(*banexg.WsClient) interface{} { return []byte(`{"type":"ping"}`) }}
	exg.Apis[MethodServerTime] = &banexg.Entry{Path: "time", Host: HostIndexer, Method: "GET", Cost: 1}
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

func (e *Dydx) Init() *errs.Error {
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

// auth signs nothing: the Indexer is public and transactions are signed inside the body, which is sent with sorted keys.
func auth(r *banexg.Req) *errs.Error {
	if r.Body != "" {
		raw, _ := json.Marshal(r.Params)
		r.Body = string(raw)
	}
	return nil
}

// Capabilities: the market data and stream interfaces below plus the account and trading ones of a TradingVenue.
// There is no balance stream, mark price stream, leverage manager or order edit (dYdX orders cannot be amended).
var (
	_ banexg.Venue            = (*Dydx)(nil)
	_ banexg.TradingVenue     = (*Dydx)(nil)
	_ banexg.OrderBookWatcher = (*Dydx)(nil)
	_ banexg.OHLCVWatcher     = (*Dydx)(nil)
	_ banexg.TradeWatcher     = (*Dydx)(nil)
	_ banexg.MyTradeWatcher   = (*Dydx)(nil)
	_ banexg.PositionWatcher  = (*Dydx)(nil)
	_ banexg.PositionFetcher  = (*Dydx)(nil)
	_ banexg.FundingFetcher   = (*Dydx)(nil)
	_ banexg.MyTradesFetcher  = (*Dydx)(nil)
)

var _ banexg.AccountAccessFetcher = (*Dydx)(nil)
