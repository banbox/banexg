package bingx

import "testing"

// Total is the equity with the open profit inside it, repeated in UPol, and Free+Used=Total.
func TestSwapBalanceIsEquity(t *testing.T) {
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, item := range map[string]*swapBalance{
		"with equity":    {Asset: "USDT", Balance: 1000, Equity: 950, Unrealized: -50, Available: 700, Used: 200},
		"without equity": {Asset: "USDT", Balance: 1000, Unrealized: -50, Available: 700, Used: 200},
	} {
		a := parseSwapBalance(e, []*swapBalance{item}).Assets["USDT"]
		if a.Total != 950 || a.Free != 700 || a.Used != 250 || a.UPol != -50 {
			t.Errorf("%s: %+v", name, a)
		}
	}
}
