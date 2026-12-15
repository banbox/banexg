package oanda

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Oanda)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: orderSpec sends "@<clientOrderId>" as the order specifier (biz_order.go; https://developer.oanda.com/rest-live-v20/order-df/ OrderSpecifier).
func (*Oanda) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeOpen,
		Evidence:        banexg.ClientIDEvidenceDocumented,
		Source:          `https://developer.oanda.com/rest-live-v20/transaction-df/`,
		Retrieved:       "2026-12-14",
		Note:            `TransactionRejectReason CLIENT_ORDER_ID_ALREADY_EXISTS: "The client Order ID specified is already assigned to another pending Order"; reuse after the order is no longer pending is allowed.`,
		Lookup:          banexg.ClientLookupAny,
		LookupEvidence:  banexg.ClientIDEvidenceInferred,
		LookupSource:    `https://developer.oanda.com/rest-live-v20/order-ep/`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET accounts/{id}/orders/@{clientID} ("Get details for a single Order in an Account") has no state filter and its OrderState includes FILLED and CANCELLED; no retention window is documented.`,
	}
}
