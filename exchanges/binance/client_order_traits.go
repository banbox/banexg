package binance

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Binance)(nil)

// Reuse: spot newClientOrderId is unique among open orders, a repeat is rejected unless the previous one is filled
// (https://developers.binance.com/docs/binance-spot-api-docs/rest-api/trading-endpoints); errors.go maps -2010 and -4116.
// Lookup: FetchOrder sends origClientOrderId but also an empty orderId (biz_order.go:33); server tolerance is unverified.
func (*Binance) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: false}
}
