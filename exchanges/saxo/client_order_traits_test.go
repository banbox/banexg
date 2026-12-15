package saxo

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Saxo)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseDuplicate,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceDocumented,
		MaxLen:         50,
		Lookup:         banexg.ClientLookupNone,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
