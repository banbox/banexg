package kis

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestClientOrderTraits(t *testing.T) {
	var e *Kis
	got := e.ClientOrderTraits()
	want := banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseNone, LookupByClientID: false}
	if got != want {
		t.Fatalf("traits %+v, want %+v", got, want)
	}
}
