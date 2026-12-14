package mexc

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*MEXC)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: MEXC spot/futures docs do not say what a repeated newClientOrderId/externalOid does (spot doc example shows two orders sharing a clientOrderId); errors.go maps 603 only generically, so Unknown.
// Lookup: FetchOrder sends origClientOrderId (spot) / external_oid (futures), mexc/biz_order.go setOrderRef and MethodFutGetOrderExt.
func (*MEXC) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
