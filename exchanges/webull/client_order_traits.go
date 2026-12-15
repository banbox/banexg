package webull

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Webull)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: Order.ID is the client_order_id and FetchOrder falls back to ParamClientOrderId (biz_order.go:304-312).
func (*Webull) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceInferred,
		Source:           `https://developer.webull.com/apis/docs/trade-api/stock`,
		Retrieved:        "2026-12-14",
		MaxLen:           32,
		Note:             `"Unique client-defined order ID (max 32 chars, must be unique per account)" / "Each client_order_id must be unique."; the rejection and its error text are not documented (the errors.go substring match is a guess).`,
		LookupByClientID: true,
	}
}
