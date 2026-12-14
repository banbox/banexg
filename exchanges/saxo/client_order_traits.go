package saxo

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Saxo)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: ExternalReference uniqueness is not documented or verified; the CodeDuplicateRequest in errors.go is for x-request-id, not the client id.
// Lookup: FetchOrder matches Order.ID only (biz_order.go:412).
func (*Saxo) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
