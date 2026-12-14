package htx

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*HTX)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: spot docs (huobiapi.github.io/docs/spot/v1/en/ error table) invalid-client-order-id: duplicated within the last 24h;
// linear/inverse swap docs (huobiapi.github.io/docs/usdt_swap/v1/en/) error 1050 "order number is repeated"; both mapped in errors.go.
// Lookup: FetchOrder uses clientOrderId (spot by-cid endpoint) or client_order_id (linear, inverse), htx/biz_order.go and biz_inverse.go.
func (*HTX) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
