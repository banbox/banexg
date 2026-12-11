package china

import (
	"math"
	"testing"

	"github.com/banbox/banexg"
	"github.com/shopspring/decimal"
)

func TestNeutralRuleMetadata(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
	cu, err := exg.MapMarket("cu2102", 2021)
	if err != nil {
		t.Fatal(err)
	}
	// the listing exchange is a MIC, the product root and the underlying share the exchange's spelling, CNY throughout
	if cu.Product != "cu" || cu.Underlying != "cu" || cu.ExgReal != "XSGE" || cu.ListingMIC() != "XSGE" {
		t.Fatalf("identity: %q %q %q", cu.Product, cu.Underlying, cu.ExgReal)
	}
	if cu.Quote != "CNY" || cu.Settle != "CNY" || cu.QuoteID != "CNY" || cu.SettleID != "CNY" {
		t.Fatalf("currency: %q %q", cu.Quote, cu.Settle)
	}
	if fee, err := exg.CalculateFee(cu.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 50000, false, nil); err != nil ||
		fee.Currency != "CNY" || !near(fee.Cost, 50) || !near(fee.QuoteCost, 50) { // 1 lot x 5 t x 50000 x 0.02%
		t.Fatalf("fee: %+v %v", fee, err)
	}
	for id, mic := range map[string]string{"SR2105": "XZCE", "IF2103": "CCFX", "m2105": "XDCE", "sc2103": "XINE", "si2412": "GFEX"} {
		if m, err := exg.MapMarket(id, 2021); err != nil || m.ExgReal != mic || m.Underlying != m.Product || m.Settle != "CNY" {
			t.Fatalf("%s: %v %+v", id, err, m)
		}
	}
	fs := cu.FeeSpec
	if fs == nil || fs.Currency != "CNY" || fs.Source != banexg.FeeSourceVenue || len(fs.Items) != 1 {
		t.Fatalf("fee spec: %+v", fs)
	}
	it := fs.Items[0]
	if it.Basis != banexg.FeeBasisNotional || !near(it.Rate, 2e-4) || it.CloseToday == nil || !near(*it.CloseToday, 4e-4) {
		t.Fatalf("cu fee: %+v", it)
	}
	if ms := cu.MarginSpec; ms == nil || !near(ms.InitLong, 0.15) || !near(ms.InitShort, 0.15) || ms.Source != banexg.MarginSourceVenue {
		t.Fatalf("margin: %+v", ms)
	}
	r := cu.Rules
	if r == nil || r.PriceLimit != banexg.TriYes || !near(r.LimitUpPct, 0.06) || r.CloseMode != banexg.CloseModeTodayFlag ||
		r.ShortSell != banexg.TriYes || r.Delivery != banexg.DeliveryPhysical {
		t.Fatalf("rules: %+v", r)
	}
	if n, ok := r.SellLock(); !ok || n != 0 {
		t.Fatal("futures are T+0")
	}
	// CFFEX keeps the upper-case product, is cash settled and has one close flag
	ifm, err := exg.MapMarket("IF2103", 2021)
	if err != nil {
		t.Fatal(err)
	}
	if ifm.Product != "IF" || ifm.Rules.CloseMode != banexg.CloseModeFlag || ifm.Rules.Delivery != banexg.DeliveryCash {
		t.Fatalf("IF: %q %+v", ifm.Product, ifm.Rules)
	}
	// rb has no separate close-today rate: unknown in the spec, and charged like a close
	rb, err := exg.MapMarket("rb2105", 2021)
	if err != nil {
		t.Fatal(err)
	}
	if it := rb.FeeSpec.Items[0]; it.CloseToday != nil || !near(it.Rate, 4e-4) {
		t.Fatalf("rb fee: %+v", it)
	}
	calc := makeCalcFee(exg)
	plain, err := calc(rb, "CNY", false, decimal.NewFromInt(1), decimal.NewFromInt(4000), nil)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := calc(rb, "CNY", false, decimal.NewFromInt(1), decimal.NewFromInt(4000), map[string]interface{}{banexg.ParamOffset: banexg.OffsetCloseToday})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Cost != 16 || ct.Cost != plain.Cost {
		t.Fatalf("close-today without its own rate must cost a close: %v vs %v", ct.Cost, plain.Cost)
	}
	// a per-lot fee is a per-contract item
	opt, err := exg.MapMarket("cu2102C50000", 2021)
	if err != nil {
		t.Fatal(err)
	}
	if it := opt.FeeSpec.Items[0]; it.Basis != banexg.FeeBasisContract || it.Rate != 20 {
		t.Fatalf("option fee: %+v", it)
	}
	if opt.MarginSpec != nil || opt.Rules != nil {
		t.Fatalf("options carry no margin or rules: %+v %+v", opt.MarginSpec, opt.Rules)
	}
}
