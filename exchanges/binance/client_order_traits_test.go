package binance

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestClientOrderTraits(t *testing.T) {
	banexgtest.AssertClientOrderTraits(t, (*Binance)(nil).ClientOrderTraits(), banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeOpen,
		Evidence:       banexg.ClientIDEvidenceInferred,
		MaxLen:         36,
		Lookup:         banexg.ClientLookupAny,
		LookupWindow:   90 * 24 * time.Hour,
		LookupEvidence: banexg.ClientIDEvidenceInferred,
	})
}
