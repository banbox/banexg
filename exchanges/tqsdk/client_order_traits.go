package tqsdk

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*TqSdk)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder matches order_id == id argument only (td.go:276), it never reads ParamClientOrderId.
func (*TqSdk) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseUnknown,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceUnknown,
		Source:         `https://doc.shinnytech.com/diff/latest/funcset/trade.html`,
		Retrieved:      "2026-12-14",
		MaxLen:         128,
		Charset:        `any Chinese/English characters and digits (docs say 128 bytes in the order object, 512 on insert_order)`,
		Note:           `The docs require the client to keep order_id unique per user ("需确保在一个账号中不重复") but do not say what the venue does on a repeat; the CTP duplicate-OrderRef error is only known from a third-party error table.`,
		Lookup:         banexg.ClientLookupUnknown,
		LookupEvidence: banexg.ClientIDEvidenceUnknown,
		LookupNote:     `The adapter matches order_id against the current trading day orders and never reads ParamClientOrderId; the documentation does not describe a client id query.`,
	}
}
