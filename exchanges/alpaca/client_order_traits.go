package alpaca

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Alpaca)(nil)

// Reuse: errors.go maps the 422 message "client_order_id must be unique" to CodeDuplicateRequest.
// Lookup: FetchOrder with an empty id reads ParamClientOrderId and calls MethodGetOrderByCid (biz_order.go FetchOrder).
func (*Alpaca) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
