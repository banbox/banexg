package ig

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := newStub(t, nil, map[string]interface{}{OptEpics: []interface{}{"CS.D.EURUSD.CFD.IP"}})
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	if m := markets["EUR/USD"]; m == nil || !m.Active || m.Status != "" {
		t.Fatalf("TRADEABLE EUR/USD must be Active with empty status: %+v", m)
	}
	// EDITS_ONLY: close-only keeps Active=true
	if m := markets["US500/USD"]; m == nil || !m.Active || m.Status != banexg.StatusCloseOnly {
		t.Fatalf("EDITS_ONLY US500/USD must be Active + close_only: %+v", m)
	}
	// OFFLINE
	if m := markets["AAPL/USD"]; m == nil || m.Active {
		t.Fatalf("OFFLINE AAPL/USD must not be Active: %+v", m)
	}
}
