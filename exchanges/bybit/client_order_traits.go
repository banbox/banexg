package bybit

import (
	"time"

	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Bybit)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends orderLinkId and falls back to order history (biz_order.go setBybitOrderID).
func (*Bybit) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://bybit-exchange.github.io/docs/v5/error`,
		Retrieved:       "2026-12-14",
		MaxLen:          36,
		Charset:         `letters, digits, dash, underscore`,
		Note:            `Error 110072 "OrderLinkedID is duplicate" (spot also 170141 "Duplicate clientOrderId"); create-order says orderLinkId is "always unique" without stating the scope. Closed orders: realtime keeps the recent 500, history is limited (7 days with fills only; cancelled/rejected 24 hours).`,
		Lookup:          banexg.ClientLookupAny,
		LookupWindow:    7 * 24 * time.Hour,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://bybit-exchange.github.io/docs/v5/order/order-list`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `GET v5/order/realtime then v5/order/history with orderLinkId ("openOnly param will be ignored when query by orderId or orderLinkId"). Realtime keeps the latest 500 closed orders per category; history covers 7 days; cancelled/rejected/deactivated orders of UTA linear/spot/option are kept 24 hours only (no fills). Unknown id: empty list.`,
	}
}
