package bingx

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*BingX)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends clientOrderId (swap) or clientOrderID (spot) when id is empty (biz_order.go orderRef).
func (*BingX) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://github.com/BingX-API/api-ai-skills/blob/main/skills/references/error-codes.md`,
		Retrieved:       "2026-12-14",
		MaxLen:          40,
		Charset:         `letters, digits, underscore (swap: lowercased)`,
		Note:            `Official BingX-API repository error table: 101481 "The clientOrderID has already been used. Use a unique clientOrderID for each new order." Spot doc: "Must be unique across active orders"; swap doc: "must be unique per order". The portal pages are client-rendered and were not readable.`,
		Lookup:          banexg.ClientLookupUnspecified,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://bingx-api.github.io/docs/`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `Spot GET openApi/spot/v1/trade/query (clientOrderID, "Only supports a query range of 2 hours") and swap GET openApi/swap/v2/trade/order (clientOrderId, unknown order: 80016). Neither page says which order states are returned.`,
	}
}
