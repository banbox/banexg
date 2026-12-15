package deribit

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Deribit)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder requires order_id (biz_order.go:337).
func (*Deribit) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseUnknown,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceUnknown,
		Source:         `https://docs.deribit.com/api-reference/trading/private-buy`,
		Retrieved:      "2026-12-14",
		MaxLen:         64,
		Note:           `The client order id is sent as the order "label" (max 64 characters); the Deribit docs state nothing about repeated labels (the earlier "duplicates are accepted" came from the adapter readme, not from Deribit). private/get_order_state_by_label exists but only covers orders closed within the last 30 minutes and the adapter does not use it.`,
		Lookup:         banexg.ClientLookupUnknown,
		LookupEvidence: banexg.ClientIDEvidenceUnknown,
		LookupNote:     `The adapter requires order_id (get_order_state). The venue offers private/get_order_state_by_label (returns a list, "only returns orders that closed within the last 30 minutes") which FetchOrder does not use.`,
	}
}
