package paradex

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Paradex)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: errors.go maps DUPLICATED_CLIENT_ID to CodeDuplicateRequest; listed in https://docs.paradex.trade/api/prod/orders/new 400 errors (scope undocumented).
// Lookup: FetchOrder uses MethodGetByCid orders/by_client_id/{client_id} (biz_order.go orderRef).
func (*Paradex) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
