package ig

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*IG)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: errors.go maps DUPLICATE_ORDER_ERROR, but IG docs of dealReference reuse were not verified, so unknown.
// Lookup: FetchOrder matches dealId only and never reads ParamClientOrderId, ig/biz_order.go FetchOrder.
func (*IG) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
