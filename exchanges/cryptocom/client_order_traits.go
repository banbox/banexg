package cryptocom

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Cryptocom)(nil)

// Reuse: errors.go maps reason codes 204/205 to CodeDuplicateRequest; not confirmed against the official table.
// Lookup: FetchOrder/CancelOrder send client_oid when ParamClientOrderId is set (biz_order.go idArgs).
func (*Cryptocom) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
