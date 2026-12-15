package grvt

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Grvt)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends client_order_id when the venue id is empty, grvt/biz_order.go FetchOrder.
func (*Grvt) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeOpen,
		Evidence:        banexg.ClientIDEvidenceDocumented,
		Source:          `https://github.com/gravity-technologies/grvt-pysdk/blob/main/src/pysdk/grvt_ccxt_utils.py`,
		Retrieved:       "2026-12-14",
		Charset:         `uint64 as string; client machines use [2^63, 2^64-1]`,
		Note:            `Official SDK: "This value must be unique for all active orders in a subaccount ... When GRVT Backend receives an order with duplicate client_order_id, it will reject the order". The official error table (api-docs.grvt.io) was not reachable; code 2012 comes from the adapter fixture.`,
		Lookup:          banexg.ClientLookupUnspecified,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://github.com/gravity-technologies/grvt-pysdk/blob/main/src/pysdk/grvt_raw_types.py`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `ApiGetOrderRequest has a client_order_id filter (official SDK types). The API reference was not reachable; which states are returned and for how long is not documented.`,
	}
}
