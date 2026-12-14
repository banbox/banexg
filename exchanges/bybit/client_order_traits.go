package bybit

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Bybit)(nil)

// Reuse: error 110072 "OrderLinkedID is duplicate" (https://bybit-exchange.github.io/docs/v5/error); orderLinkId must be unique
// (https://bybit-exchange.github.io/docs/v5/order/create-order). Note common_util.go maps 110072 to CodeParamInvalid, not CodeDuplicateRequest.
// Lookup: FetchOrder sends orderLinkId and falls back to order history (biz_order.go setBybitOrderID).
func (*Bybit) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
