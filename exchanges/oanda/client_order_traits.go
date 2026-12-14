package oanda

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Oanda)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: errors.go maps CLIENT_ORDER_ID_ALREADY_EXISTS to CodeDuplicateRequest (OANDA v20 OrderCreate 400 error).
// Lookup: orderSpec sends "@<clientOrderId>" as the order specifier (biz_order.go; https://developer.oanda.com/rest-live-v20/order-df/ OrderSpecifier).
func (*Oanda) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
