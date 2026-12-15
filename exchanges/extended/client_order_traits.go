package extended

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Extended)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder reads ParamClientOrderId and queries MethodOrderByExt (externalId), extended/biz_order.go FetchOrder.
func (*Extended) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseUnknown,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceUnknown,
		Source:          `https://api.docs.extended.exchange/`,
		Retrieved:       "2026-12-14",
		Note:            `Error table lists 1134 "Duplicate Order" without tying it to a repeated externalId (it may be content-based); the adapter maps it to CodeDuplicateRequest.`,
		Lookup:          banexg.ClientLookupAny,
		LookupEvidence:  banexg.ClientIDEvidenceInferred,
		LookupSource:    `https://api.docs.extended.exchange/`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET user/orders/external/{externalId}: "Get orders by external id for the authenticated sub-account". Open orders and history are separate endpoints, so this one appears unfiltered, but neither scope nor retention is stated; the history endpoint drops closed non-filled orders after 7 days.`,
	}
}
