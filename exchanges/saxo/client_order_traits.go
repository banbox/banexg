package saxo

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Saxo)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder matches Order.ID only (biz_order.go:412); the Saxo API has no query by ExternalReference.
func (*Saxo) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseDuplicate,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceDocumented,
		Source:          `https://openapi.help.saxo/hc/en-us/articles/4418504615057-How-do-I-label-orders-with-a-client-defined-order-ID`,
		Retrieved:       "2026-12-14",
		MaxLen:          50,
		Charset:         `free text`,
		Note:            `"The submitted value is not checked for uniqueness, and orders will not be rejected if a repeated ExternalReference is submitted." The CodeDuplicateRequest of errors.go is the separate 15 second x-request-id rule (https://www.developer.saxo/openapi/learn/rate-limiting).`,
		Lookup:          banexg.ClientLookupNone,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://developer.saxo/openapi/referencedocs/port/v1/orders`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET /port/v1/orders and /cs/v1/audit/orderactivities filter by OrderId, Status and time only; ExternalReference is not a query key.`,
	}
}
