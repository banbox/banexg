package okx

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestParseInstrumentSpec(t *testing.T) {
	exg, _ := New(nil)
	opt := parseInstrument(exg, &Instrument{InstType: InstTypeOption, InstId: "BTC-USD-270129-96000-P", InstFamily: "BTC-USD",
		Uly: "BTC-USD", SettleCcy: "BTC", CtType: "inverse", ExpTime: "1801209600000", Stk: "96000", OptType: "P"})
	if opt.Exercise != banexg.ExerciseEuropean || opt.Rules == nil || opt.Rules.Delivery != banexg.DeliveryCash {
		t.Fatalf("exercise style and delivery are data: %+v %+v", opt.Exercise, opt.Rules)
	}
	if opt.Strike != 96000 || opt.OptionType != "put" || opt.Expiry != 1801209600000 || opt.ExpiryDatetime != "2027-01-29T08:00:00Z" || opt.Underlying != "BTC-USD" {
		t.Fatalf("option %+v", opt)
	}
	fut := parseInstrument(exg, &Instrument{InstType: InstTypeFutures, InstId: "BTC-USDT-261225", BaseCcy: "BTC", QuoteCcy: "USDT",
		SettleCcy: "USDT", CtType: "linear", ExpTime: "1798185600000"})
	if fut.Expiry != 1798185600000 || fut.ExpiryDatetime == "" || fut.Type != banexg.MarketLinear {
		t.Fatalf("future %+v", fut)
	}
	if swap := parseInstrument(exg, &Instrument{InstType: InstTypeSwap, InstId: "BTC-USDT-SWAP", CtType: "linear"}); swap.Expiry != 0 || swap.ExpiryDatetime != "" {
		t.Fatalf("swap %+v", swap)
	}
}

// OKX sends empty baseCcy/quoteCcy for derivatives; the unified market must still name them, or pair
// filtering by base/quote currency finds no contract.
func TestParseInstrumentDerivativeCurrencies(t *testing.T) {
	exg, _ := newMockOKX(t, nil)
	cases := []struct {
		inst                Instrument
		base, quote, settle string
	}{
		{Instrument{InstType: InstTypeSwap, InstId: "BTC-USDT-SWAP", InstFamily: "BTC-USDT", SettleCcy: "USDT", CtType: "linear"}, "BTC", "USDT", "USDT"},
		{Instrument{InstType: InstTypeSwap, InstId: "BTC-USD-SWAP", InstFamily: "BTC-USD", SettleCcy: "BTC", CtType: "inverse"}, "BTC", "USD", "BTC"},
		{Instrument{InstType: InstTypeFutures, InstId: "BTC-USDT-261225", InstFamily: "BTC-USDT", SettleCcy: "USDT", CtType: "linear", ExpTime: "1798185600000"}, "BTC", "USDT", "USDT"},
		{Instrument{InstType: InstTypeSpot, InstId: "BTC-USDT", BaseCcy: "BTC", QuoteCcy: "USDT"}, "BTC", "USDT", ""},
	}
	for _, c := range cases {
		m := parseInstrument(exg, &c.inst)
		if m.Base != c.base || m.Quote != c.quote || m.Settle != c.settle {
			t.Fatalf("%s: base=%q quote=%q settle=%q, want %q %q %q", c.inst.InstId, m.Base, m.Quote, m.Settle, c.base, c.quote, c.settle)
		}
	}
}
