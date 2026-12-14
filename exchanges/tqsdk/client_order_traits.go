package tqsdk

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*TqSdk)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: the order_id sent in insert_order is the client id; the broker answer to a repeated one is undocumented/unverified.
// Lookup: FetchOrder matches order_id == id argument only (td.go:276), it never reads ParamClientOrderId.
func (*TqSdk) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
