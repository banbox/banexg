package ctrader

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*CTrader)(nil)

// Reuse: OpenAPI clientOrderId uniqueness is undocumented and the adapter has no duplicate mapping (errors.go).
// Lookup: FetchOrder needs a numeric order id (biz_order.go orderID).
func (*CTrader) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
