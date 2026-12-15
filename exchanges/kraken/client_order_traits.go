package kraken

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Kraken)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: spot FetchOrder requires the txid; futures reads cliOrdIds only for open or just-closed orders, kraken/biz_order.go FetchOrder.
func (*Kraken) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseRejected,
		Scope:          banexg.ClientIDScopeOpen,
		Evidence:       banexg.ClientIDEvidenceInferred,
		Source:         `https://docs.kraken.com/exchange/guides/general/clordid`,
		Retrieved:      "2026-12-14",
		Note:           `Spot: "Kraken verifies cl_ord_id uniqueness across open orders for each client" (no error string documented, scope open). Futures (documented): cliOrdId "must be globally unique", a repeat answers sendStatus clientOrderIdAlreadyExist (https://docs.kraken.com/api/docs/futures-api/trading/send-order/). Spot max 18 chars or UUID, futures 100.`,
		Lookup:         banexg.ClientLookupUnknown,
		LookupEvidence: banexg.ClientIDEvidenceUnknown,
		LookupNote:     `Spot QueryOrders lists cl_ord_id as optional but txid as required, and the adapter requires the txid; futures orders/status (cliOrdIds) covers open orders and orders filled or cancelled within the last 5 seconds only (documented), which the adapter uses.`,
	}
}
