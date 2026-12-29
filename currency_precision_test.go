package banexg

import "testing"

// Markets quote a currency's precision as tick sizes or as decimals; the finest step must win every time,
// whatever order the market table is visited in.
func TestSetCurrenciesPicksFinestStep(t *testing.T) {
	markets := MarketMap{
		"A/USDT": {Symbol: "A/USDT", Quote: "USDT", Precision: &Precision{Price: 1e-11, ModePrice: PrecModeTickSize}},
		"B/USDT": {Symbol: "B/USDT", Quote: "USDT", Precision: &Precision{Quote: 14, ModeQuote: PrecModeDecimalPlace}},
		"C/USDT": {Symbol: "C/USDT", Quote: "USDT", Precision: &Precision{Quote: 0.1, ModeQuote: PrecModeTickSize}},
		"D/USDT": {Symbol: "D/USDT", Quote: "USDT", Precision: &Precision{Quote: 2, ModeQuote: PrecModeDecimalPlace}},
	}
	for i := 0; i < 50; i++ {
		e := &Exchange{}
		e.setCurrencies(nil, markets)
		got := e.CurrencyByCode("USDT")
		if got.Precision != 14 || got.PrecMode != PrecModeDecimalPlace {
			t.Fatalf("run %d: USDT precision %v mode %d", i, got.Precision, got.PrecMode)
		}
	}
}

// A settlement currency that is neither side of any pair still needs its metadata.
func TestSetCurrenciesIncludesSettleCurrency(t *testing.T) {
	e := &Exchange{}
	e.setCurrencies(nil, MarketMap{"BTC/USD:USDC": {Symbol: "BTC/USD:USDC", Base: "BTC", Quote: "USD", Settle: "USDC"}})
	got := e.CurrencyByCode("USDC")
	if got == nil || got.Precision != 8 || got.PrecMode != PrecModeDecimalPlace {
		t.Fatalf("USDC metadata: %+v", got)
	}
}
