package zerodha

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"
)

// Equities are Active, indices are quote-only, and a derivative is Active exactly until its expiry has passed.
func TestMarketsActiveStatus(t *testing.T) {
	s := stubServer(t, nil, nil)
	markets, err := s.exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"INFY.NS", "RELIANCE.BO"} {
		if m := markets[sym]; m == nil || !m.Active {
			t.Errorf("%s should be Active: %+v", sym, m)
		}
	}
	if m := markets["NIFTY 50.NS"]; m == nil || m.Active {
		t.Errorf("index must not be Active: %+v", m)
	}
	// NIFTY2580724400CE expired on 2025-08-07: it must not be Active whatever the dump lists
	old := markets["NIFTY/INR:INR-250807-24400-C"]
	if old == nil || old.Active {
		t.Errorf("expired option must not be Active: %+v", old)
	}
	now := fixtureNowMS
	for sym, m := range markets {
		if m.Expiry > 0 && m.Active != (m.Expiry > now) {
			t.Errorf("%s: Active=%v, expiry %s", sym, m.Active, m.ExpiryDatetime)
		}
	}
}

// fixtureNowMS pins "now" of the derivative expiry check to the date of the recorded instrument dump.
var fixtureNowMS = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
