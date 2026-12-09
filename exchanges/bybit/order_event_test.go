package bybit

import (
	"strings"
	"testing"
)

func TestBuildClientOrderIDLengthLimit(t *testing.T) {
	e := &Bybit{}
	long := strings.Repeat("x", 80)
	for _, randomize := range []bool{false, true} {
		id := e.BuildClientOrderID("bot", 12345, long, randomize)
		if len(id) > bybitMaxClientOrderIDLen {
			t.Fatalf("id too long (%d): %s", len(id), id)
		}
		if got := e.ParseClientOrderID("bot", id); got != 12345 {
			t.Fatalf("round trip failed: %d from %s", got, id)
		}
	}
	if id := e.BuildClientOrderID("bot", 7, "ab", false); id != "bot_7_ab" {
		t.Fatalf("short id changed: %s", id)
	}
}
