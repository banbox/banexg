package zerodha

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Zerodha)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: the client id is sent as the free-form tag; uniqueness is not documented or verified.
// Lookup: FetchOrder needs the order_id (orderHistory); tag is not searchable.
func (*Zerodha) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
