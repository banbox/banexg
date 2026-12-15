package kucoin

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*KuCoin)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         40,
		Lookup:         banexg.ClientLookupAny,
		LookupWindow:   7 * 24 * time.Hour,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
