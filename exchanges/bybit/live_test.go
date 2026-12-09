package bybit

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Bybit's public endpoints without keys. Run with BANEXG_LIVE=1.
func TestLive_PublicWithoutKeys(t *testing.T) {
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil { // one retry for transient connection failures
		if _, err = exg.LoadMarkets(true, nil); err != nil {
			t.Fatalf("load markets without keys: %v", err)
		}
	}
	for _, sym := range []string{"BTC/USDT", "BTC/USDT:USDT"} {
		m, err := exg.GetMarket(sym)
		if err != nil || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("market %s: %v %+v", sym, err, m)
		}
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 || tk.Ask < tk.Bid {
			t.Fatalf("ticker %s: %v %+v", sym, err, tk)
		}
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 {
			t.Fatalf("ohlcv %s: %v %v", sym, err, ks)
		}
	}
}
