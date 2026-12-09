package china

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestChina_MapMarket(t *testing.T) {
	exg, err := New(map[string]interface{}{
		banexg.OptMarketType:   banexg.MarketLinear,
		banexg.OptContractType: banexg.MarketSwap,
	})
	if err != nil {
		panic(err)
	}
	type Item struct {
		code   string
		year   int
		result string
	}
	items := []*Item{
		{code: "AP005", year: 2019, result: "AP2005"},
		{code: "AP005", year: 2020, result: "AP2005"},
		{code: "ag2102", year: 2020, result: "AG2102"},
		{code: "ag2102", year: 2021, result: "AG2102"},
	}
	for _, it := range items {
		mar, err := exg.MapMarket(it.code, it.year)
		if err != nil {
			panic(err)
		}
		if mar.Symbol != it.result {
			t.Error(it.code, it.year, it.result, mar.Symbol)
		}
	}
}

// Futures carry product code, margin rate and delivery month from the rules and the contract id; continuous
// contracts have no delivery month and options no margin rate.
func TestMarketProductFields(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	m, err := exg.MapMarket("AP005", 2019)
	if err != nil {
		t.Fatal(err)
	}
	if m.Underlying != "AP" || m.Futures == nil || m.Futures.DeliveryMonth != 202005 || m.MarginRate <= 0 || m.MarginRate*m.Limits.Leverage.Min < 0.999 || m.MarginRate*m.Limits.Leverage.Min > 1.001 {
		t.Fatalf("futures %+v %+v", m, m.Futures)
	}
	if sr, err := exg.MapMarket("SR701", 2026); err != nil || sr.MarginRate != 0.14 || sr.Futures.DeliveryMonth != 202701 {
		t.Fatalf("SR701 %+v %v", sr, err)
	}
	if main, err := exg.MapMarket("SR888", 0); err != nil || main.Futures != nil || main.Underlying != "SR" {
		t.Fatalf("SR888 %+v %v", main, err)
	}
	if opt, err := exg.MapMarket("SR701C6200", 2026); err != nil || opt.MarginRate != 0 || opt.Futures != nil {
		t.Fatalf("option %+v %v", opt, err)
	}
}

func TestMissingRules(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.MapMarket("", 0); err == nil {
		t.Fatal("empty id accepted")
	}
	if marginLeverage(0) != 0 || marginLeverage(10) != 10 {
		t.Fatal("leverage of a margin ratio")
	}
	base := &ItemMarket{Fee: &Fee{Val: -999}}
	item := &ItemMarket{Extend: "b"}
	item.Resolve(map[string]*ItemMarket{"b": base})
	item.Fee.ParseStd()
	if base.Fee.Val != -999 || item.Fee.Val != 0 {
		t.Fatalf("shared fee rewritten: %v %v", base.Fee, item.Fee)
	}
}
