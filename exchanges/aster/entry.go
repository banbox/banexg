package aster

import (
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/exchanges/binance"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

// Aster reuses the Binance adapter for everything that is wire compatible (Aster futures and spot v3
// share Binance's paths, parameters, payloads and ws streams) and replaces hosts, signing and a few endpoints.
type Aster struct {
	*binance.Binance
	lastNonce atomic.Int64
	wallets   onchain.Wallets
}

func hosts(spot, fut, wsSpot, wsFut string) map[string]string {
	return map[string]string{
		binance.HostFApiPublic:    fut + "/fapi/v3",
		binance.HostFApiPublicV2:  fut + "/fapi/v3",
		binance.HostFApiPrivate:   fut + "/fapi/v3",
		binance.HostFApiPrivateV2: fut + "/fapi/v3",
		binance.HostPublic:        spot + "/api/v3",
		binance.HostPrivate:       spot + "/api/v3",
		banexg.MarketSpot:         wsSpot + "/ws",
		banexg.MarketLinear:       wsFut + "/ws",
	}
}

func New(options map[string]interface{}) (*Aster, *errs.Error) {
	bn, err := binance.New(options)
	if err != nil {
		return nil, err
	}
	exg := &Aster{Binance: bn}
	bn.ExgInfo.ID, bn.ExgInfo.Name = "aster", "Aster"
	bn.ExgInfo.Countries = nil
	h := bn.Hosts
	h.Prod = hosts("https://sapi.asterdex.com", "https://fapi.asterdex.com", "wss://sstream.asterdex.com", "wss://fstream.asterdex.com")
	h.Test = hosts("https://sapi.asterdex-testnet.com", "https://fapi.asterdex-testnet.com", "wss://sstream.asterdex-testnet.com", "wss://fstream.asterdex-testnet.com")
	h.Variants = nil
	h.Www = "https://www.asterdex.com"
	h.Doc = []string{"https://github.com/asterdex/api-docs"}
	h.Fees = "https://docs.asterdex.com/product/asterex-simple/fees-and-slippage"
	if err = h.Select(utils.GetMapVal(options, banexg.OptEnv, ""), utils.GetMapVal(options, banexg.OptSite, ""), options[banexg.OptHosts]); err != nil {
		return nil, err
	}
	bn.Fees = &banexg.ExgFee{
		Main:   &banexg.TradeFee{FeeSide: "get", Percentage: true, Taker: 0.00035, Maker: 0.0001},
		Linear: &banexg.TradeFee{FeeSide: "quote", Percentage: true, Taker: 0.00035, Maker: 0.0001},
	}
	// only the futures v3 and spot v3 roots exist; drop the binance endpoints of every other host
	for key, api := range bn.Apis {
		if _, ok := h.Prod[api.Host]; !ok {
			delete(bn.Apis, key)
		}
	}
	if _, ok := options[banexg.OptCareMarkets]; !ok {
		bn.CareMarkets = []string{banexg.MarketSpot, banexg.MarketLinear}
	}
	bn.AccountMarkets = []string{banexg.MarketSpot, banexg.MarketLinear}
	bn.Apis[binance.MethodFapiPrivateGetLeverageBracket].Path = "leverageBrackets"
	bn.Apis[MethodRegisterAgent] = &banexg.Entry{Path: "registerAndApproveAgent", Host: binance.HostFApiPublic, Method: "POST", Cost: 50, Risky: true}
	bn.Apis[MethodWalletTransfer] = &banexg.Entry{Path: "asset/wallet/transfer", Host: binance.HostFApiPrivate, Method: "POST", Cost: 50, Risky: true}
	bn.Apis[MethodWithdraw] = &banexg.Entry{Path: "aster/user-withdraw", Host: binance.HostPrivate, Method: "POST", Cost: 1, Risky: true}
	bn.Apis[MethodWithdrawFee] = &banexg.Entry{Path: "aster/withdraw/estimateFee", Host: binance.HostPublic, Method: "GET", Cost: 1}
	bn.Self = exg
	bn.FetchCurrencies = nil
	bn.NoAlgoOrder = true // Aster has no algoOrder endpoint: STOP/TAKE_PROFIT/TRAILING types use /order
	// signing needs only the wallet key; ApiKey is the master wallet address and defaults to the signer
	bn.CredKeys = map[string]bool{"Secret": true}
	bn.Auth, bn.Split = exg.auth, split
	for _, api := range bn.Apis {
		api.Auth = privateHosts[api.Host]
	}
	bn.Spec = venueSpec
	return exg, nil
}

func NewExchange(options map[string]interface{}) (banexg.Venue, *errs.Error) {
	exg, err := New(options)
	if err != nil {
		return nil, err
	}
	return exg, nil
}

// The methods below hide promoted binance methods that Aster cannot serve (no options, no eapi host; the archive
// fetchers read data.binance.vision, which would return Binance data; derivatives metrics need the futures/data host).
// Each signature differs from its banexg capability on purpose, so the type assertion for that capability fails and
// callers cannot call it.
func (*Aster) FetchGreeks()                    {}
func (*Aster) FetchOHLCVArchive()              {}
func (*Aster) FetchPriceOHLCVArchive()         {}
func (*Aster) FetchFundingRateArchive()        {}
func (*Aster) FetchDerivativesMetricsArchive() {}
func (*Aster) FetchDerivativesMetrics()        {}

var (
	_ banexg.SpotExchange     = (*Aster)(nil)
	_ banexg.OrderEditor      = (*Aster)(nil)
	_ banexg.PositionFetcher  = (*Aster)(nil)
	_ banexg.IncomeFetcher    = (*Aster)(nil)
	_ banexg.PositionWatcher  = (*Aster)(nil)
	_ banexg.LeverageManager  = (*Aster)(nil)
	_ banexg.FundingFetcher   = (*Aster)(nil)
	_ banexg.MarkPriceWatcher = (*Aster)(nil)
)

var (
	_ banexg.AccountConfigWatcher  = (*Aster)(nil)
	_ banexg.ClientOrderCapability = (*Aster)(nil)
	_ banexg.ExecutionCapability   = (*Aster)(nil)
	_ banexg.FundingCashCapability = (*Aster)(nil)
	_ banexg.MarginModeSetter      = (*Aster)(nil)
	_ banexg.MyTradesFetcher       = (*Aster)(nil)
)

// BuildClientOrderID is Binance's layout. It is declared here so that it works without an instance
// (bex.ClientOrderOf): the promoted method would dereference the embedded adapter.
func (*Aster) BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string {
	return (*binance.Binance)(nil).BuildClientOrderID(namespace, orderID, clientID, randomize)
}
