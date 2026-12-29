package banexg

import (
	"math/rand/v2"
	"testing"
)

// The same markets in any order (MarketMap iteration is random) give the same currencies: the finest step a market
// states, never fewer than MinCurrencyDecimals, and the venue's own list where it has the currency.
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
	want := map[string]float64{"BTC": 8, "USDT": 10, "PEPE": 8, "WEI": 12, "ETH": 8, "USD": 8, "USDC": 8}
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
			want["DAI"], want["USDT"] = 10, 8
		} else {
			delete(want, "DAI")
			want["USDT"] = 10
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

// An upgrade must not brick a stored ledger: whatever scale earlier releases derived from market precisions (values
// measured on live public markets, 2026-12, old rule against new) stays in force, and only a new ledger takes the
// current precision.
func TestLedgerDecimalsKeepsPersistedScale(t *testing.T) {
	e := &Exchange{}
	e.setCurrencies(nil, MarketMap{"BTC/USDT": {Symbol: "BTC/USDT", Base: "BTC", Quote: "USDT",
		Precision: &Precision{Quote: 0.01, ModeQuote: PrecModeTickSize}}})
	cur := e.CurrencyByCode("USDT")
	if got := cur.LedgerDecimals(-1); got != 8 || cur.Decimals() != 8 {
		t.Fatalf("new ledger: %d", got)
	}
	// bybit 13, bingx 16, htx 14, bitget 2, coin margined 0
	for _, stored := range []int{13, 16, 14, 8, 6, 2, 0} {
		if got := cur.LedgerDecimals(stored); got != stored {
			t.Errorf("stored %d: got %d", stored, got)
		}
	}
	var gone *Currency
	if gone.LedgerDecimals(10) != 10 || gone.Decimals() != 0 {
		t.Error("a currency the venue no longer lists keeps its stored scale")
	}
	if cur.LedgerDecimals(MaxCurrencyDecimals+1) != 8 {
		t.Error("an impossible stored scale is ignored")
	}
}
