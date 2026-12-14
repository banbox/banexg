package edgex

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Edgex)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: edgeX docs/adapter give no duplicate-clientOrderId behaviour (no CodeDuplicateRequest mapping in errors.go), so unknown.
// Lookup: FetchOrder reads ParamClientOrderId and queries MethodOrderByCid (clientOrderIdList), edgex/biz_order.go FetchOrder.
func (*Edgex) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
