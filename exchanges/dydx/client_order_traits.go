package dydx

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Dydx)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder reads an Indexer uuid only (biz_account.go FetchOrder); the Indexer has no query by client id.
func (*Dydx) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseUnknown,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceUnknown,
		Source:          `https://raw.githubusercontent.com/dydxprotocol/v4-chain/main/proto/dydxprotocol/clob/order.proto`,
		Retrieved:       "2026-12-14",
		Charset:         `uint32 integer`,
		Note:            `Proto comment: client_id is "unique with respect to the specific sub account", but the order id is (subaccount, clientId, flags, clobPair) and a short-term order repeating it is treated as a replacement (memclob.go), while stateful repeats are not documented; one value does not hold for both.`,
		Lookup:          banexg.ClientLookupNone,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://docs.dydx.xyz/indexer-client/http`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `The Indexer gets an order by id and lists orders by ticker, side, status, type and limit; there is no client id key.`,
	}
}
