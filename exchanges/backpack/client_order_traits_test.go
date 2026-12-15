package backpack

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Backpack)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceDocumented,
		Lookup:         banexg.ClientLookupOpen,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
