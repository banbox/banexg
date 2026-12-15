package hyperliquid

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Hyperliquid)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: fetchOrderRaw sends the cloid as oid in orderStatus, hyperliquid/biz_account.go.
func (*Hyperliquid) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseUnknown,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceUnknown,
		Source:          `https://hyperliquid.gitbook.io/hyperliquid-docs/for-developers/api/exchange-endpoint`,
		Retrieved:       "2026-12-14",
		Charset:         `0x + 32 hex digits (128 bit)`,
		Note:            `cloid is described only as an "optional 128 bit hex string"; the docs say nothing about repeats and list no duplicate error.`,
		Lookup:          banexg.ClientLookupAny,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://hyperliquid.gitbook.io/hyperliquid-docs/for-developers/api/info-endpoint`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `Retention is not stated in the documentation (no explicit "kept without limit" sentence), so NotFoundProvesAbsent stays false. info orderStatus with oid = cloid: statuses include filled, canceled and rejected. No retention window is documented; an unknown id answers unknownOid.`,
	}
}
