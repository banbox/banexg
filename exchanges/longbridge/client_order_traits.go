package longbridge

import (
	"time"

	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Longbridge)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder only sends order_id and never reads ParamClientOrderId, longbridge/biz_order.go FetchOrder.
func (*Longbridge) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseIdempotent,
		Scope:           banexg.ClientIDScopeWindow,
		Window:          10 * time.Minute,
		Evidence:        banexg.ClientIDEvidenceDocumented,
		Source:          `https://open.longbridge.com/en/docs/trade/order/submit`,
		Retrieved:       "2026-12-14",
		Charset:         `unique identifier (UUID suggested)`,
		Note:            `"The server caches this request ID for 10 minutes. If a request with the same ID is received within this period, it returns the same response without creating a duplicate order." Reuse after the window is not documented; error 403202 "duplicate request" concerns a replayed X-Timestamp, not this id.`,
		Lookup:          banexg.ClientLookupNone,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://open.longportapp.com/en/docs/trade/order/order_detail`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `order_detail, today_orders and history_orders take no client id key; the remark is a response field only.`,
	}
}
