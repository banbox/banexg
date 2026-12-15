package mexc

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*MEXC)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseUnknown,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceUnknown,
		MaxLen:         32,
		Lookup:         banexg.ClientLookupAny,
		LookupWindow:   7 * 24 * time.Hour,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
