package binance

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Binance)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeOpen,
		Evidence:         banexg.ClientIDEvidenceInferred,
		MaxLen:           36,
		LookupByClientID: false,
	})
}
