package aster

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Aster)(nil)

// Reuse: Aster docs mirror Binance (spot: same newClientOrderId is rejected unless the previous order is filled;
// futures: unique among open orders), https://asterdex.github.io/aster-api-website/spot-v3/account&trades
// Lookup: FetchOrder is Binance's, which sends an empty orderId next to origClientOrderId; server tolerance is unverified.
func (*Aster) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: false}
}
