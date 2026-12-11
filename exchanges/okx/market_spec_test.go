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
