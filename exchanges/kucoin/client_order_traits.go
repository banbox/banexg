package kucoin

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*KuCoin)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: KuCoin docs (kucoin.com/docs-new spot/futures add-order) call clientOid a unique id but do not state the repeat result,
// and errors.go only has a generic text match, so unknown.
// Lookup: orderRequest uses the byClientOid endpoints for spot and futures when id is empty, kucoin/biz_order.go.
func (*KuCoin) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
