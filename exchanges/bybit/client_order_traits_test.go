package bybit

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Bybit)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         36,
		Lookup:         banexg.ClientLookupAny,
		LookupWindow:   7 * 24 * time.Hour,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
