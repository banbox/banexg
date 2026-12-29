package banexg

import (
	"slices"

	"github.com/banbox/banexg/utils"
)

// KlineRevision is one change of what FetchOHLCV returns for a series. Klines a consumer stored under the old
// behaviour are wrong and have to be deleted and downloaded again; banexg cannot repair stored data.
type KlineRevision struct {
	Exchange   string   // "" every venue
	Markets    []string // MarketSpot, MarketLinear, MarketInverse, MarketOption
	TimeFrames []string // nil: every timeframe
	// PriceType "" is about where trade bars open. Otherwise the request for that price series used to return trade
	// candles, so whatever is stored as the series is suspect.
	PriceType string
	// OldOpenMS is where the old bars opened, relative to the current grid (UTC 00:00 based): -8h means 16:00 UTC the
	// day before. Alignment changes only.
	OldOpenMS int64
	// FixedIn is the first release with the current behaviour.
	FixedIn string
}

const revHour = int64(3600 * 1000)

// venues that returned trade candles for any price series up to v1.0.5
var priceTypeIgnored = []string{"bingx", "coinbase", "cryptocom", "deribit", "dydx", "edgex", "grvt", "htx",
	"hyperliquid", "kucoin", "lighter", "mexc", "pacifica", "paradex"}

func klineRevisionTable() []KlineRevision {
	var all = []string{MarketSpot, MarketLinear, MarketInverse}
	var withOption = []string{MarketSpot, MarketLinear, MarketInverse, MarketOption}
	var contracts = []string{MarketLinear, MarketInverse}
	var days = []string{"1d", "3d", "1w", "1M"}
	res := []KlineRevision{
		{Exchange: "bitget", Markets: all, TimeFrames: []string{"6h", "12h"}, OldOpenMS: 4 * revHour, FixedIn: "v1.0.2"},
		{Exchange: "bitget", Markets: all, TimeFrames: days, OldOpenMS: -8 * revHour, FixedIn: "v1.0.2"},
		{Exchange: "htx", Markets: all, TimeFrames: []string{"1d", "1w", "1M"}, OldOpenMS: -8 * revHour, FixedIn: "v1.0.6"},
		{Exchange: "deribit", Markets: withOption, TimeFrames: []string{"3h", "6h"}, OldOpenMS: 2 * revHour, FixedIn: "v1.0.6"},
		{Exchange: "deribit", Markets: withOption, TimeFrames: []string{"12h", "1d"}, OldOpenMS: 8 * revHour, FixedIn: "v1.0.6"},
		// only months older than 5 days, which no release up to v1.0.5 could read
		{Exchange: "bingx", Markets: []string{MarketSpot}, TimeFrames: []string{"1M"}, OldOpenMS: -8 * revHour, FixedIn: "v1.0.6"},
	}
	for _, price := range []string{PriceTypeMark, PriceTypeIndex, PriceTypePremiumIndex} {
		for _, venue := range priceTypeIgnored {
			res = append(res, KlineRevision{Exchange: venue, Markets: contracts, PriceType: price, FixedIn: "v1.0.6"})
		}
	}
	return res
}

// KlineRevisions lists what changed for a venue (its ID, see Info().ID) in the klines FetchOHLCV returns. A price
// series stored by a consumer that passed the request key "price" instead of ParamPriceType is polluted on every
// venue, listed here or not.
func KlineRevisions(exchange string) []KlineRevision {
	return slices.DeleteFunc(klineRevisionTable(), func(r KlineRevision) bool {
		return r.Exchange != "" && r.Exchange != exchange
	})
}

// Affects reports whether stored klines of this series are covered by the revision ("" priceType: trade klines).
func (r KlineRevision) Affects(market, timeframe, priceType string) bool {
	return r.PriceType == priceType && slices.Contains(r.Markets, market) &&
		(r.TimeFrames == nil || slices.Contains(r.TimeFrames, timeframe))
}

// MisalignedKline reports that a stored bar of timeframe cannot come from the current FetchOHLCV of a venue with an
// alignment revision: it does not open on the UTC grid (bars of a day and longer: not at 00:00 UTC).
func MisalignedKline(timeframe string, openMS int64) bool {
	secs, err := utils.TFToSecSafe(timeframe)
	if err != nil || secs <= 0 {
		return false
	}
	return openMS%min(int64(secs)*1000, 24*revHour) != 0
}
