package ig

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*IG)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder matches dealId only and never reads ParamClientOrderId, ig/biz_order.go FetchOrder.
func (*IG) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseUnknown,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceUnknown,
		Source:           `https://labs.ig.com/reference/confirms-deal-reference.html`,
		Retrieved:        "2026-12-14",
		MaxLen:           30,
		Charset:          `[A-Za-z0-9_-]`,
		Note:             `Confirms reason DUPLICATE_ORDER_ERROR ("a duplicate of a previously issued order") is not tied to dealReference; the confirm lookup by dealReference is short-lived and not what FetchOrder uses.`,
		LookupByClientID: false,
	}
}
