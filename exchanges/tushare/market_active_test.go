package tushare

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// The recorded stock_basic only lists stocks with list_status L: all of them are Active with no abnormal Status.
func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	for _, sym := range []string{"000001.SZ", "600519.SH", "688981.SH", "430047.BJ"} {
		m, ok := markets[sym]
		if !ok || !m.Active || m.Status != "" {
			t.Errorf("%s should be Active with empty status: %+v", sym, m)
		}
	}
}
