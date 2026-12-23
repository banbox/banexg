package banexg

import (
	"math/rand/v2"
	"testing"
)

// The same markets in any order (MarketMap iteration is random) give the same currencies, and price ticks of a
// cheap coin or a pair's quote step do not become the precision of the quote currency.
func TestCurrencyPrecisionDoesNotDependOnMarketOrder(t *testing.T) {
	list := []*Market{
		{Symbol: "BTC/USDT", Base: "BTC", Quote: "USDT", BaseID: "XBT", QuoteID: "USDT",
			Precision: &Precision{Base: 8, ModeBase: PrecModeDecimalPlace, Quote: 6, ModeQuote: PrecModeDecimalPlace}},
		{Symbol: "PEPE/USDT", Base: "PEPE", Quote: "USDT", BaseID: "PEPE", QuoteID: "USDT",
			Precision: &Precision{Price: 1e-10, ModePrice: PrecModeTickSize, Amount: 100, ModeAmount: PrecModeTickSize}},
		{Symbol: "WEI/USDT", Base: "WEI", Quote: "USDT",
			Precision: &Precision{Base: 1e-12, ModeBase: PrecModeTickSize, Quote: 0.0001, ModeQuote: PrecModeTickSize}},
		{Symbol: "ETH/BTC:BTC", Base: "ETH", Quote: "BTC", Settle: "BTC", BaseID: "XETH", QuoteID: "BTC", SettleID: "BTC"},
		{Symbol: "BTC/USD:USDC", Base: "BTC", Quote: "USD", Settle: "USDC", BaseID: "BTC", SettleID: "USDC"},
	}
	want := map[string]float64{"BTC": 8, "USDT": 8, "PEPE": 8, "WEI": 8, "ETH": 8, "USD": 8, "USDC": 8}
	venueList := CurrencyMap{"USDT": {ID: "USDT", Code: "USDT", Name: "Tether", Precision: 6, PrecMode: PrecModeDecimalPlace},
		"DAI": {ID: "DAI", Code: "DAI", Precision: 1e-10, PrecMode: PrecModeTickSize}}
	var firstBtcID string
	for round := range 40 {
		rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
		markets := MarketMap{}
		for _, m := range list {
			markets[m.Symbol] = m
		}
		e := &Exchange{ExgInfo: &ExgInfo{}}
		var currs CurrencyMap
		if round%2 == 1 {
			currs = venueList // a process with an API key
		}
		e.setCurrencies(currs, markets)
		if round%2 == 1 {
			want["DAI"] = 10
		} else {
			delete(want, "DAI")
		}
		for code, prec := range want {
			c := e.CurrenciesByCode[code]
			if c == nil || c.Precision != prec || c.PrecMode != PrecModeDecimalPlace {
				t.Fatalf("%s: %+v want %v decimals", code, c, prec)
			}
		}
		if firstBtcID == "" {
			firstBtcID = e.CurrenciesByCode["BTC"].ID
		}
		if e.CurrenciesByCode["BTC"].ID != firstBtcID || e.SafeCurrency("XBT").Code != "BTC" || e.SafeCurrency("BTC").Code != "BTC" {
			t.Fatalf("ids: %q", e.CurrenciesByCode["BTC"].ID)
		}
	}
	if venueList["USDT"].Precision != 6 {
		t.Fatal("the venue list was modified")
	}
}
