package coinbase

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Coinbase)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder requires the venue order id (biz_order.go:241).
func (*Coinbase) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseIdempotent,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceDocumented,
		Source:         `https://docs.cdp.coinbase.com/api-reference/advanced-trade-api/rest-api/orders/create-order`,
		Retrieved:      "2026-12-14",
		Note:           `"If the ID provided is not unique, the order will not be created and the order corresponding with that ID will be returned instead." The NewOrderFailureReason enum also lists DUPLICATE_CLIENT_ORDER_ID, so a failure response is possible too; both map to CodeDuplicateRequest. Scope is not stated.`,
		Lookup:         banexg.ClientLookupUnknown,
		LookupEvidence: banexg.ClientIDEvidenceUnknown,
		LookupNote:     `The adapter requires the venue order id (biz_order.go FetchOrder) and sends only order_id. Get Order lists client_order_id only as a deprecated query parameter without saying it replaces order_id; List Orders has no client id filter.`,
	}
}
