package deribit

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Deribit)(nil)

// Reuse: the client order id is sent as the free-form order label; readme.md says duplicates are accepted.
// Lookup: FetchOrder requires order_id (biz_order.go:337).
func (*Deribit) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseDuplicate, LookupByClientID: false}
}
