package bitget

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Bitget)(nil)

// Reuse: error 40786 "Duplicate clientOid" (biz_test.go:260, biz_order_test.go:272); uniqueness holds among open orders
// (https://www.bitget.com/docs/uta/best-practices-guide).
// Lookup: FetchOrder sends clientOid when id is empty (biz_order.go setOrderID).
func (*Bitget) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
