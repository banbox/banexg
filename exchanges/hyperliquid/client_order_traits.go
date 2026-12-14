package hyperliquid

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Hyperliquid)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: Hyperliquid docs (gitbook exchange-endpoint) describe cloid only as an optional 128 bit hex id and say nothing about
// repeats; errors.go only has a generic "duplicate" text match, so unknown.
// Lookup: fetchOrderRaw sends the cloid as oid in orderStatus, hyperliquid/biz_account.go.
func (*Hyperliquid) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
