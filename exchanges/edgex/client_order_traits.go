package edgex

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Edgex)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder reads ParamClientOrderId and queries MethodOrderByCid (clientOrderIdList), edgex/biz_order.go FetchOrder.
func (*Edgex) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseUnknown,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceUnknown,
		Source:          `https://edgex-1.gitbook.io/edgeX-documentation/api-v2/private-api/order-api.md`,
		Retrieved:       "2026-12-14",
		Note:            `createOrder calls clientOrderId "Client-defined ID for idempotency checks" but no duplicate behaviour or error code is documented.`,
		Lookup:          banexg.ClientLookupUnspecified,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://edgex-1.gitbook.io/edgeX-documentation/api-v2/private-api/order-api.md`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET getOrderByClientOrderId (batch, clientOrderIdList). The page states no state filter and no retention window; the response status enum includes FILLED and CANCELED.`,
	}
}
