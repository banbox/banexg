package grvt

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Grvt)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: errors.go maps 2012 (fixture grvt_test.go: "Client Order ID overlaps with existing active order") to CodeDuplicateRequest;
// uniqueness holds among active orders only.
// Lookup: FetchOrder sends client_order_id when the venue id is empty, grvt/biz_order.go FetchOrder.
func (*Grvt) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
