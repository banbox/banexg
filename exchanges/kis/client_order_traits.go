package kis

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Kis)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: KIS orders have no client order id (kis/readme.md, biz_order.go: clientOrderId is NotSupport).
// Lookup: not applicable, no client order id.
func (*Kis) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseNone, LookupByClientID: false}
}
