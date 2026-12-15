package pacifica

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Pacifica)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder with an empty id uses fetchByClientID (biz_order.go:443-452).
func (*Pacifica) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://docs.pacifica.fi/api-documentation/api/error-codes`,
		Retrieved:       "2026-12-14",
		Charset:         `UUID`,
		Note:            `Official error table (422 business errors): code 36 DUPLICATE_CLIENT_ORDER_ID; no rule text and no scope. The venue has no query by client id (only by integer order id); the adapter scans open orders and recent history.`,
		Lookup:          banexg.ClientLookupOpen,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://docs.pacifica.fi/api-documentation/api/rest-api/orders/get-order-history`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `There is no server-side client id filter: the adapter matches the client order id among open orders and the latest history pages (three pages), so older closed orders are not found.`,
	}
}
