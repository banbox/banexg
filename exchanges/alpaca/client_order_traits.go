package alpaca

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Alpaca)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder with an empty id reads ParamClientOrderId and calls MethodGetOrderByCid (biz_order.go FetchOrder).
func (*Alpaca) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeOpen,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://alpaca.markets/learn/how-to-fix-common-trading-api-errors-at-alpaca`,
		Retrieved:       "2026-12-14",
		MaxLen:          128,
		Note:            `Alpaca error guide: HTTP 422 "client_order_id must be unique" when the id was used by another active order; the API reference only states "<= 128 characters".`,
		Lookup:          banexg.ClientLookupUnspecified,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://docs.alpaca.markets/reference/getorderbyclientorderid`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET v2/orders:by_client_order_id. The page says the order status can be queried by client order id but states neither which order states it returns nor a retention window.`,
	}
}
