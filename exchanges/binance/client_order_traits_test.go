package binance

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	got := (*Binance)(nil).ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: false}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
