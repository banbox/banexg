package bingx

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	got := (*BingX)(nil).ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
