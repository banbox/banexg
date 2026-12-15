package paradex

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Paradex)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         64,
		Lookup:         banexg.ClientLookupOpen,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
