package okx

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*OKX)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder setOrderID sends clOrdId when no ordId is given (biz_order.go:10-22).
func (*OKX) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeOpen,
		Evidence:        banexg.ClientIDEvidenceDocumented,
		Source:          `https://www.okx.com/docs-v5/en/`,
		Retrieved:       "2026-12-14",
		MaxLen:          32,
		Charset:         `case-sensitive letters and digits only`,
		Note:            `"clOrdId must be unique among all currently pending (live or partially_filled) orders in the account. Once an order reaches a terminal state ... the same clOrdId may be reused"; error 51016 "Client order ID already exists."`,
		Lookup:          banexg.ClientLookupAny,
		LookupEvidence:  banexg.ClientIDEvidenceInferred,
		LookupSource:    `https://www.okx.com/docs-v5/en/#order-book-trading-trade-get-order-details`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET /api/v5/trade/order with clOrdId; the example shows a filled order and state covers filled/canceled, but no retention window is stated. A clOrdId shared by several orders returns the latest one. Unknown order: 51603.`,
	}
}
