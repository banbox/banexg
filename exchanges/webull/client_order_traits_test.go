package webull

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Webull)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         32,
		Lookup:         banexg.ClientLookupAny,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
