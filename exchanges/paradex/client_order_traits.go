package paradex

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Paradex)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder uses MethodGetByCid orders/by_client_id/{client_id} (biz_order.go orderRef).
func (*Paradex) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://docs.paradex.trade/api/prod/orders/new`,
		Retrieved:       "2026-12-14",
		MaxLen:          64,
		Note:            `POST /v1/orders lists DUPLICATED_CLIENT_ID among the 400 errors; no rule text and no scope. GET /v1/orders/by_client_id "Only returns orders in OPEN status".`,
		Lookup:          banexg.ClientLookupOpen,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://docs.paradex.trade/api/prod/orders/get-by-client-id`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `"Get an order by client id. Only returns orders in OPEN status." On not found the adapter scans the latest 1000 history orders, so older closed orders are not found.`,
	}
}
