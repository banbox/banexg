package coinbase

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	got := (*Coinbase)(nil).ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseIdempotent, LookupByClientID: false}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
