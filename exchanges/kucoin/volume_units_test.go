package kucoin

import (
	"math"
	"testing"

	"github.com/banbox/banexg"
)

// Captured from XBTUSDM (1 lot = 1 USD): the REST row and the push both serve only lots, twice. Linear pushes carry
// turnover then lots.
func TestInverseVolumeUnits(t *testing.T) {
	market := &banexg.Market{Symbol: "BTC/USD:BTC", Contract: true, Inverse: true, ContractSize: 1}
	rows, err := parseFutKlines([]byte(`[[1797961860000,45098.2,45122.9,45092.9,45119.0,875,875.0]]`), market)
	if err != nil {
		t.Fatal(err)
	}
	// Quote = 875 lots x 1 USD; Volume = 875 / ((45122.9+45092.9+45119.0)/3)
	if k := rows[0]; k.Quote != 875 || math.Abs(k.Volume-875/45111.6) > 1e-12 {
		t.Fatalf("klines: %+v", k)
	}
}
