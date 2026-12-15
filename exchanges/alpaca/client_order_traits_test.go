package alpaca

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Alpaca)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeOpen,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         128,
		Lookup:         banexg.ClientLookupUnspecified,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
