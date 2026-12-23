package banexg

import "testing"

// Coin-settled options are flagged Inverse like the futures of their family, but their amounts are base units.
func TestOptionsAreNotFaceValued(t *testing.T) {
	future := &Market{Contract: true, Inverse: true, ContractSize: 100}
	option := &Market{Contract: true, Inverse: true, Option: true, ContractSize: 0.01}
	if SizeMul(future) != 1 || FillCost(future, 2, 50000) != 200 {
		t.Fatal("inverse futures count contracts of a quote face value")
	}
	if SizeMul(option) != 0.01 || FillCost(option, 2, 0.06) != 0.12 {
		t.Fatalf("option: size %v cost %v", SizeMul(option), FillCost(option, 2, 0.06))
	}
}
