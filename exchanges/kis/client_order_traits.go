package kis

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Kis)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: not applicable, no client order id (kis/readme.md, biz_order.go: clientOrderId is NotSupport).
func (*Kis) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseNone,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceInferred,
		Source:           `https://github.com/koreainvestment/open-trading-api/blob/main/examples_llm/domestic_stock/order_cash/order_cash.py`,
		Retrieved:        "2026-12-14",
		Note:             `The official order sample sends no client id field; the API portal parameter table was not reachable (403).`,
		LookupByClientID: false,
	}
}
