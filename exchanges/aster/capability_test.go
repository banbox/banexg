package aster

import (
	"testing"

	"github.com/banbox/banexg"
)

// Aster embeds binance.Binance but has no options, no Binance Vision archive and no futures/data host: the promoted
// capabilities that depend on them must not leak through.
func TestAsterDoesNotClaimBinanceOnlyCapabilities(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	assertNot[banexg.GreeksFetcher](t, exg)
	assertNot[banexg.OHLCVArchiveFetcher](t, exg)
	assertNot[banexg.PriceOHLCVArchiveFetcher](t, exg)
	assertNot[banexg.FundingRateArchiveFetcher](t, exg)
	assertNot[banexg.DerivativesMetricsArchiveFetcher](t, exg)
	assertNot[banexg.DerivativesMetricsFetcher](t, exg)
	if _, aerr := banexg.As[banexg.OHLCVFetcher](exg); aerr != nil {
		t.Fatalf("existing capability lost: %v", aerr)
	}
	if _, aerr := banexg.As[banexg.OnchainExchange](exg); aerr != nil {
		t.Fatalf("existing capability lost: %v", aerr)
	}
}

func assertNot[T any](t *testing.T, v banexg.Venue) {
	t.Helper()
	if _, aerr := banexg.As[T](v); aerr == nil {
		t.Fatalf("aster must not satisfy %T", (*T)(nil))
	}
}
