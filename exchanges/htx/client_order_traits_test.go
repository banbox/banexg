package htx

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*HTX)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseUnknown,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceUnknown,
		MaxLen:         64,
		Lookup:         banexg.ClientLookupAny,
		LookupWindow:   time.Hour * 2,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
