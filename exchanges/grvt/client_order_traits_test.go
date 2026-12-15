package grvt

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Grvt)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeOpen,
		Evidence:       banexg.ClientIDEvidenceDocumented,
		Lookup:         banexg.ClientLookupUnspecified,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
