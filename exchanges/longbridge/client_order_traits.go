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
		Reuse:            banexg.ClientIDReuseIdempotent,
		Scope:            banexg.ClientIDScopeWindow,
		Window:           10 * time.Minute,
		Evidence:         banexg.ClientIDEvidenceDocumented,
		Source:           `https://open.longbridge.com/en/docs/trade/order/submit`,
		Retrieved:        "2026-12-14",
		Charset:          `unique identifier (UUID suggested)`,
		Note:             `"The server caches this request ID for 10 minutes. If a request with the same ID is received within this period, it returns the same response without creating a duplicate order." Reuse after the window is not documented; error 403202 "duplicate request" concerns a replayed X-Timestamp, not this id.`,
		LookupByClientID: false,
	}
}
