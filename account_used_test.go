package banexg

import "testing"

func TestAssetUsedFromTotal(t *testing.T) {
	a := (&Asset{Free: 4834.3, Total: 4992.9, Used: 1}).UsedFromTotal()
	if a.Used != 158.6 {
		t.Fatalf("used = %v", a.Used)
	}
	// cross collateral: more is available than this currency's equity
	a = (&Asset{Free: 100, Total: 10, Used: 3}).UsedFromTotal()
	if a.Used != 3 {
		t.Fatalf("used = %v", a.Used)
	}
}
