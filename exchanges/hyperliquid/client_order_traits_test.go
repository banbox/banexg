package hyperliquid

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	var e *Hyperliquid
	got := e.ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
