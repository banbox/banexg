package htx

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*HTX)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder uses clientOrderId (spot by-cid endpoint) or client_order_id (linear, inverse), htx/biz_order.go and biz_inverse.go.
func (*HTX) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseUnknown,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceUnknown,
		Source:           `https://huobiapi.github.io/docs/spot/v1/en/`,
		Retrieved:        "2026-12-14",
		MaxLen:           64,
		Note:             `Conflicting official text. Spot: "The uniqueness of the clientOrderId ... will no longer be verified" (changelog 2021.5.26) versus the error table row invalid-client-order-id "duplicated (within last 24h)". Linear/inverse swap: error 1050 "Customer's order number is repeated" is not tied to client_order_id (https://huobiapi.github.io/docs/usdt_swap/v1/en/). Lookup by client id is documented for orders placed within 8 hours.`,
		LookupByClientID: true,
		LookupClosed:     true,
	}
}
