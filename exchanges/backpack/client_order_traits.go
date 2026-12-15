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
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceDocumented,
		Source:          `https://docs.backpack.exchange/`,
		Retrieved:       "2026-12-14",
		Charset:         `uint32 integer`,
		Note:            `Official text lists "a client order ID that is already in use" among the reasons a taker order is rejected; no scope and no per-error message are documented. GET /api/v1/order only returns resting orders.`,
		Lookup:          banexg.ClientLookupOpen,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://docs.backpack.exchange/`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET api/v1/order with clientId: "This only returns the order if it is resting on the order book (i.e. has not been completely filled, expired, or cancelled)"; a closed order answers 404 order not found.`,
	}
}
