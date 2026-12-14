package deribit

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	got := (*Deribit)(nil).ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseDuplicate, LookupByClientID: false}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
