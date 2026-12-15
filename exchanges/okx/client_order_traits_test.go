package okx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*OKX)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeOpen,
		Evidence:       banexg.ClientIDEvidenceDocumented,
		MaxLen:         32,
		Lookup:         banexg.ClientLookupAny,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
