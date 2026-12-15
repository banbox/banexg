package backpack

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Backpack)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends clientId when id is empty (biz_order.go orderRef); only open orders are found.
func (*Backpack) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceDocumented,
		Source:           `https://docs.backpack.exchange/`,
		Retrieved:        "2026-12-14",
		Charset:          `uint32 integer`,
		Note:             `Official text lists "a client order ID that is already in use" among the reasons a taker order is rejected; no scope and no per-error message are documented. GET /api/v1/order only returns resting orders.`,
		LookupByClientID: true,
	}
}
