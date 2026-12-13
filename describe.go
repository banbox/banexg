package banexg

import (
	"maps"
	"reflect"
	"slices"
)

// ParamDoc documents one constructor option or call parameter.
type ParamDoc struct {
	Key, Doc string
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
	VenueSpec
}

var capabilityTypes = []reflect.Type{
	capType[OHLCVFetcher](), capType[TickerFetcher](), capType[LastPriceFetcher](), capType[OrderBookFetcher](),
	capType[OrderBookWatcher](), capType[OHLCVWatcher](), capType[TradeWatcher](), capType[BalanceFetcher](),
	capType[AccountAccessFetcher](), capType[OrderFetcher](), capType[MyTradesFetcher](), capType[PositionFetcher](),
	capType[IncomeFetcher](), capType[MyTradeWatcher](), capType[BalanceWatcher](), capType[PositionWatcher](),
	capType[AccountConfigWatcher](), capType[OrderTrader](), capType[OrderEditor](), capType[LeverageSetter](),
	capType[LeverageBrackets](), capType[LeverageBracketsIniter](), capType[MarginModeSetter](), capType[FundingFetcher](), capType[MarkPriceWatcher](),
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
