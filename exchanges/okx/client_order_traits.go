package okx

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*OKX)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: errors.go maps 51016 (duplicated clOrdId; uniqueness is among live orders) to CodeDuplicateRequest.
// Lookup: FetchOrder setOrderID sends clOrdId when no ordId is given (biz_order.go:10-22).
func (*OKX) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
