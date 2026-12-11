package binance

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestTickersMethod(t *testing.T) {
	cases := []struct {
		market, method string
		quoteOnly      bool
		want           string
	}{
		{banexg.MarketSpot, "", false, MethodPublicGetTicker24hr},
		{banexg.MarketLinear, "", false, MethodFapiPublicGetTicker24hr},
		{banexg.MarketSpot, "bookTicker", false, MethodPublicGetTickerBookTicker},
		{banexg.MarketSpot, "", true, MethodPublicGetTickerBookTicker},
		{banexg.MarketLinear, "", true, MethodFapiPublicGetTickerBookTicker},
		{banexg.MarketInverse, "", true, MethodDapiPublicGetTickerBookTicker},
		{banexg.MarketOption, "", true, MethodEapiPublicGetTicker}, // no book ticker: the full one
	}
	for _, c := range cases {
		if got, err := tickersMethod(c.market, c.method, c.quoteOnly); err != nil || got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
	if _, err := tickersMethod(banexg.MarketOption, "bookTicker", false); err == nil {
		t.Error("option bookTicker must fail")
	}
	if _, err := tickersMethod(banexg.MarketSpot, "x", false); err == nil {
		t.Error("unknown method must fail")
	}
}
