package bitget

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Bitget)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends clientOid when id is empty (biz_order.go setOrderID).
func (*Bitget) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeOpen,
		Evidence:         banexg.ClientIDEvidenceInferred,
		Source:           `https://www.bitget.com/docs/uta/error-code/common-error-handling`,
		Retrieved:        "2026-12-14",
		MaxLen:           32,
		Charset:          `^[\.A-Z\:/a-z0-9_-]{1,32}$ (UTA place order)`,
		Note:             `UTA: error 25212 "Duplicate clientOid", "clientOid cannot be reused while an order is open; it can be reused after the order is filled or cancelled"; best-practices: "The clientOid uniqueness check applies only to all open orders". Classic v2 lists 43118 "clientOrderId duplicate" / 45034 "clientOid duplicate" without scope; 40786 is in no official table.`,
		LookupByClientID: true,
	}
}
