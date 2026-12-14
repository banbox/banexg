package bingx

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*BingX)(nil)

// Reuse: errors.go maps 101481/109201 to CodeDuplicateRequest, but no official doc or fixture confirms their meaning.
// Lookup: FetchOrder sends clientOrderId (swap) or clientOrderID (spot) when id is empty (biz_order.go orderRef).
func (*BingX) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
