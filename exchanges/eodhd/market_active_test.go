package eodhd

import (
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, stub{
		"/exchange-symbol-list/US": func(q url.Values) string {
			if q.Get("delisted") == "1" {
				return testdata(t, "symbols_us_delisted.json")
			}
			return testdata(t, "symbols_us.json")
		},
		"/v2/exchange-details/US":  testdata(t, "exchange_details_us.json"),
		"/exchange-symbol-list/HK": testdata(t, "symbols_hk.json"),
		"/v2/exchange-details/HK":  testdata(t, "exchange_details_hk.json"),
	}, map[string]interface{}{banexg.OptExchanges: []string{"US", "HK"}, OptDelisted: true})
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	if m := markets["AAPL.US"]; m == nil || !m.Active {
		t.Fatalf("AAPL.US must be Active: %+v", m)
	}
	if m := markets["LEH.US"]; m == nil || m.Active {
		t.Fatalf("delisted LEH.US must not be Active: %+v", m)
	}
}
