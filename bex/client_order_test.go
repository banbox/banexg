package bex

import (
	"testing"

	"github.com/banbox/banexg"
)

// The id layout is a property of the venue: every builder must work on the typed nil adapter.
func TestClientOrderOf(t *testing.T) {
	if ClientOrderOf("nope") != nil || ClientOrderOf("tushare") != nil {
		t.Fatal("unknown venue or venue without the capability")
	}
	n := 0
	for name, e := range newExgs {
		if _, ok := e.zero.(banexg.ClientOrderCapability); !ok {
			continue
		}
		n++
		if id := ClientOrderOf(name).BuildClientOrderID("bot", 12, "tag", false); id == "" {
			t.Errorf("%s: empty id", name)
		}
	}
	if n == 0 || ClientOrderOf("binance") == nil {
		t.Fatal("no venue has the capability")
	}
}
