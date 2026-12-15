package longbridge

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Longbridge)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseIdempotent,
		Scope:          banexg.ClientIDScopeWindow,
		Window:         10 * time.Minute,
		Evidence:       banexg.ClientIDEvidenceDocumented,
		Lookup:         banexg.ClientLookupNone,
		LookupEvidence: banexg.ClientIDEvidenceDocumented,
	})
}
