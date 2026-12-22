package grvt

import (
	"testing"

	"github.com/banbox/banexg"
)

// The venue's create_time postdates years of candle history, so it must not be reported as the listing time.
func TestParseMarketLeavesListingUnknown(t *testing.T) {
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := e.parseMarket(&Instrument{Instrument: "BTC_USDT_Perp", Kind: "PERPETUAL", Base: "BTC", Quote: "USDT",
		Status: "ACTIVE", CreateTime: "1796885797000000000"}, &banexg.Info{})
	if m == nil || m.Created != 0 {
		t.Fatalf("market %+v", m)
	}
}
