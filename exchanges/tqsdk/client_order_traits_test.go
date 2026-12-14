package tqsdk

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	var e *TqSdk
	got := e.ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
