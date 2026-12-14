package webull

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Webull)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: client_order_id must be unique per account (https://developer.webull.com/apis/docs/trade-api/stock); errors.go maps duplicate/already exist to CodeDuplicateRequest.
// Lookup: Order.ID is the client_order_id and FetchOrder falls back to ParamClientOrderId (biz_order.go:304-312).
func (*Webull) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
