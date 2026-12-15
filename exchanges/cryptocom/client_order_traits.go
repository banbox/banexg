package cryptocom

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Cryptocom)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder/CancelOrder send client_oid when ParamClientOrderId is set (biz_order.go idArgs).
func (*Cryptocom) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://web.archive.org/web/20260122051641/https://exchange-docs.crypto.com/exchange/v1/rest-ws/index.html`,
		Retrieved:       "2026-12-14",
		MaxLen:          36,
		Note:            `Official error table (archived copy; the live host now blocks automated clients): "204 | 400 | DUPLICATE_CLORDID | Duplicate client order id". 205 DUPLICATE_ORDERID and 40006 DUPLICATE_REQUEST are order-id / request duplicates and map to the same code. No scope is stated.`,
		Lookup:          banexg.ClientLookupAny,
		LookupEvidence:  banexg.ClientIDEvidenceInferred,
		LookupSource:    `https://exchange-docs.crypto.com/exchange/v1/rest-ws/index.html`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `private/get-order-detail with client_oid (changelog 2022-11-30: "Support using client_oid to query in private/get-order-detail REST API"). The documented status values include FILLED, CANCELED and EXPIRED, but no sentence states the scope or a retention window.`,
	}
}
