package extended

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Extended)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: errors.go maps code 1134 "Duplicate Order" to CodeDuplicateRequest, but the Extended API docs (api.docs.extended.exchange error table)
// do not say it is triggered by a repeated externalId, so unknown.
// Lookup: FetchOrder reads ParamClientOrderId and queries MethodOrderByExt (externalId), extended/biz_order.go FetchOrder.
func (*Extended) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
