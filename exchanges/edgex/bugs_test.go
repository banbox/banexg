package edgex

import "testing"

func TestFlatValueFloatIsPlain(t *testing.T) {
	if got := flatValue(1000000.0); got != "1000000" {
		t.Fatalf("got %s", got)
	}
}

func TestClientOrderIDRoundTrip(t *testing.T) {
	e := &Edgex{}
	id := e.BuildClientOrderID("bot", 123, "", true)
	if e.ParseClientOrderID("bot", id) != 123 || e.ParseClientOrderID("other", id) != 0 {
		t.Fatalf("round trip of %s failed", id)
	}
}
