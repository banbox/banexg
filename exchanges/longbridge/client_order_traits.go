package longbridge

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Longbridge)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: open.longbridge.com/en/docs/trade/order/submit says client_request_id is an idempotency key: within 10 minutes a repeat
// returns the original response and creates no new order.
// Lookup: FetchOrder only sends order_id and never reads ParamClientOrderId, longbridge/biz_order.go FetchOrder.
func (*Longbridge) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseIdempotent, LookupByClientID: false}
}
