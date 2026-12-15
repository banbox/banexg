package zerodha

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Zerodha)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder needs the order_id (orderHistory); tag is not searchable.
func (*Zerodha) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseUnknown,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceUnknown,
		Source:           `https://kite.trade/docs/connect/v3/orders/`,
		Retrieved:        "2026-12-14",
		MaxLen:           20,
		Charset:          `alphanumeric`,
		Note:             `tag is "a unique ID, or something that indicates a particular type or context" (max 20, alphanumeric); no duplicate rule or error exists in the docs.`,
		LookupByClientID: false,
	}
}
