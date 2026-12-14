package coinbase

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Coinbase)(nil)

// Reuse: client_order_id "If the ID provided is not unique, the order will not be created ... the order corresponding with
// that ID will be returned instead" (https://docs.cdp.coinbase.com/api-reference/advanced-trade-api/rest-api/orders/create-order).
// Lookup: FetchOrder requires the venue order id (biz_order.go:241).
func (*Coinbase) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseIdempotent, LookupByClientID: false}
}
