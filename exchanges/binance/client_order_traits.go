package binance

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Binance)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends origClientOrderId but also an empty orderId (biz_order.go:33); server tolerance is unverified.
func (*Binance) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeOpen,
		Evidence:         banexg.ClientIDEvidenceInferred,
		Source:           `https://developers.binance.com/docs/binance-spot-api-docs/rest-api/trading-endpoints`,
		Retrieved:        "2026-12-14",
		MaxLen:           36,
		Charset:          `^[\.A-Z\:/a-z0-9_-]{1,36}$ (futures)`,
		Note:             `Spot (documented): "A unique id among open orders ... accepted only when the previous one is filled, otherwise the order will be rejected" (-2010 "Duplicate order sent."). USD-M futures: scope "unique among open orders" documented, rejection only via error -4116 DUPLICATED_CLIENT_ORDER_ID "clientOrderId is duplicated" (https://developers.binance.com/docs/derivatives/usds-margined-futures/error-code), hence inferred venue-wide.`,
		LookupByClientID: false,
	}
}
