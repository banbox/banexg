package banexg

import (
	"maps"
	"reflect"
	"slices"
)

// ParamDoc documents one constructor option or call parameter.
type ParamDoc struct {
	Key, Doc string
	// Required marks an account option without which the venue's private calls (or, for a signer key, its
	// orders) fail. Only options carry it; credential fields are declared in Exchange.CredKeys.
	Required bool `json:",omitempty"`
	// Markets limits Required to these market types; empty means all.
	Markets []string `json:",omitempty"`
}

// VenueSpec is what an adapter declares once (Exchange.Spec) about its own controls: the constructor options and
// call parameters beyond the shared Opt* and Param* keys, or shared ones with a venue-specific meaning.
type VenueSpec struct {
	Options []ParamDoc
	Params  map[string][]ParamDoc // by method name, e.g. ApiCreateOrder
}

// Description tells what a venue offers, see bex.Describe.
type Description struct {
	ID, Name     string
	Assets       []string // asset classes, filled by bex.Describe
	Capabilities []string // names of the capability interfaces it implements
	Creds        []string // required Credential fields, "A|B": one of them
	TimeFrames   []string // empty: not declared
	Markets      []string // market types the adapter loads by default (CareMarkets), not a support guarantee; empty: not declared
	// AccountMarkets are the market types whose account state (balance, permissions, position mode) is read
	// separately, each through a session of that type (OptMarketType): what a read-only account check probes to
	// cover the venue. Declared by the adapter, else its default Markets; empty: not declared.
	AccountMarkets []string
	TestEnv        bool     // the constructor accepts OptEnv "test" (filled by bex.Describe, which can construct)
	TestKind       string   // how the test environment is separated: TestKindHosts, TestKindHeader or TestKindAccount; empty without one
	HostVariants   []string // named host variants OptEnv/OptSite accept (e.g. "demo", "eea"), sorted
	// Verification is how far the adapter was checked against the real venue (the Verify* constants);
	// VerificationScope says what was and was not covered. Filled by bex.Describe from the registry.
	Verification, VerificationScope string
	VenueSpec
}

// Verification levels of an adapter, as recorded in docs/support.md.
const (
	VerifyTestnet       = "testnet_verified" // orders were placed on the venue's test environment, within the stated scope
	VerifyPartly        = "partly_verified"  // some authenticated calls ran on a test environment; the order lifecycle did not
	VerifyNone          = "not_verified"     // private and trading code is tested offline only
	VerifyNotApplicable = "not_applicable"   // data-only source or local rules: nothing to verify against a trading venue
)

var capabilityTypes = []reflect.Type{
	capType[OHLCVFetcher](), capType[TickerFetcher](), capType[LastPriceFetcher](), capType[OrderBookFetcher](), capType[ServerClockFetcher](),
	capType[OrderBookWatcher](), capType[OHLCVWatcher](), capType[TradeWatcher](), capType[BalanceFetcher](),
	capType[AccountAccessFetcher](), capType[OrderFetcher](), capType[MyTradesFetcher](), capType[PositionFetcher](),
	capType[IncomeFetcher](), capType[MyTradeWatcher](), capType[BalanceWatcher](), capType[PositionWatcher](),
	capType[AccountConfigWatcher](), capType[OrderTrader](), capType[OrderEditor](), capType[LeverageSetter](),
	capType[LeverageBrackets](), capType[LeverageBracketsIniter](), capType[MarginModeSetter](), capType[PositionModeFetcher](), capType[PositionModeSetter](), capType[FundingFetcher](), capType[MarkPriceWatcher](),
	capType[GreeksFetcher](), capType[CalendarProvider](), capType[CalendarSpanProvider](), capType[PriceLimitFetcher](), capType[CorpActionFetcher](), capType[AdjFactorFetcher](),
	capType[FundamentalsFetcher](), capType[ConstituentFetcher](), capType[ContractChainFetcher](), capType[SettlementFetcher](),
	capType[SwapRateFetcher](), capType[BondInfoFetcher](), capType[YieldCurveFetcher](), capType[OHLCVArchiveFetcher](),
	capType[PriceOHLCVArchiveFetcher](), capType[FundingRateArchiveFetcher](), capType[DerivativesMetricsFetcher](),
	capType[DerivativesMetricsArchiveFetcher](), capType[ClientOrderCapability](), capType[OnchainExchange](), capType[AccountDownloadCapability](),
	capType[ArchiveURLCapability](), capType[MarketHistoryProvider](), capType[MarketSetter](),
}

func capType[T any]() reflect.Type { return reflect.TypeFor[T]() }

// Describe reports the capabilities, credentials and venue-specific controls of v.
func Describe(v Venue) *Description {
	e := v.(interface{ GetExg() *Exchange }).GetExg()
	res := &Description{ID: e.ID, Name: e.Name, VenueSpec: e.Spec, TimeFrames: slices.Sorted(maps.Keys(e.TimeFrames))}
	res.Markets = slices.Clone(e.CareMarkets)
	if res.AccountMarkets = slices.Clone(e.AccountMarkets); len(res.AccountMarkets) == 0 {
		res.AccountMarkets = slices.Clone(e.CareMarkets)
	}
	if e.Hosts != nil {
		res.HostVariants = slices.Sorted(maps.Keys(e.Hosts.Variants))
	}
	t := reflect.TypeOf(v)
	for _, c := range capabilityTypes {
		if t.Implements(c) {
			res.Capabilities = append(res.Capabilities, c.Name())
		}
	}
	for _, key := range slices.Sorted(maps.Keys(e.CredKeys)) {
		if e.CredKeys[key] {
			res.Creds = append(res.Creds, key)
		}
	}
	return res
}
