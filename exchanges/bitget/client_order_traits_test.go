package bitget

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Bitget)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeOpen,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         32,
		Lookup:         banexg.ClientLookupAny,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
