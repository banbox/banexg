package tiger

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Tiger)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder parses the numeric id only; get_order/get_orders have no user_mark filter.
func (*Tiger) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseUnknown,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceUnknown,
		Source:           `https://docs-en.itigerup.com/docs/place-order`,
		Retrieved:        "2026-12-14",
		Note:             `user_mark is described only as an order note; no uniqueness rule. Error 1100 "TRADE DUPLICATE ORDER ID" (https://docs.itigerup.com/docs/error-code) concerns the separate numeric order_id.`,
		LookupByClientID: false,
	}
}
