package lighter

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Lighter)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder falls back to ParamClientOrderId and matches ClientOrderID in open then finished orders, lighter/biz_account.go.
func (*Lighter) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://docs.lighter.xyz/developers/reference/data-structures-constants-and-errors.md`,
		Retrieved:       "2026-12-14",
		Charset:         `integer 1 .. 2^48-1, unique across markets`,
		Note:            `Official error table: 21728 "client order index already exists"; the scope is not stated. The venue has no server-side query by client_order_index; the adapter matches it client-side in open and finished orders.`,
		Lookup:          banexg.ClientLookupOpen,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://docs.lighter.xyz/api/orders/accountinactiveorders.md`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `There is no server-side client id filter: the adapter matches the client order index among the account active orders and the latest 100 inactive orders, so older closed orders are not found.`,
	}
}
