package china

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/shopspring/decimal"
)

// Futures trade in lots: Precision/Limits step is 1 and the multiplier is the ContractSize; the fee rules
// still work on units of the product, so one lot costs the same as multiplier units did.
func TestFuturesInLots(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	m, err := exg.MapMarket("ag2102", 2021)
	if err != nil {
		t.Fatal(err)
	}
	mult := m.Info.Map()["multiplier"].(float64)
	if m.Asset != banexg.AssetFuture || m.ContractSize != mult || mult <= 1 || m.Precision.Amount != 1 || m.Limits.Amount.Min != 1 ||
		banexg.SizeMul(m) != mult {
		t.Fatalf("%+v %+v", m, m.Precision)
	}
	price := decimal.NewFromInt(5000)
	byLots, err := makeCalcFee(exg)(m, "CNY", false, decimal.NewFromInt(2), price, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Fee.(*Fee).Unit == "wan" { // fee = notional x rate: 2 lots of mult units at price
		want := 2 * mult * 5000 * m.Fee.(*Fee).Val / 10000
		if d := byLots.Cost - want; d > 0.01 || d < -0.01 {
			t.Fatalf("fee %v want %v", byLots.Cost, want)
		}
	}
}
