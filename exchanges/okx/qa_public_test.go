package okx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/utils"
)

// Derivative instruments leave baseCcy/quoteCcy empty: the market still names its base and quote.
func TestDerivativeMarketsHaveBaseAndQuote(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var rows []*Instrument
	if err := utils.UnmarshalString(banexgtest.Fixture(t, "instruments_derivatives.json"), &rows, utils.JsonNumDefault); err != nil {
		t.Fatal(err)
	}
	want := []banexg.Market{
		{Base: "BTC", Quote: "USDT", Settle: "USDT"},
		{Base: "BTC", Quote: "USD", Settle: "BTC"},
		{Base: "BTC", Quote: "USD", Settle: "BTC"},
	}
	for i, inst := range rows {
		m := parseInstrument(exg, inst)
		if m.Base != want[i].Base || m.Quote != want[i].Quote || m.Settle != want[i].Settle {
			t.Errorf("%s: base=%q quote=%q settle=%q", inst.InstId, m.Base, m.Quote, m.Settle)
		}
	}
}
