package aster

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Aster)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder is Binance's, which sends an empty orderId next to origClientOrderId; server tolerance is unverified.
func (*Aster) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeOpen,
		Evidence:         banexg.ClientIDEvidenceInferred,
		Source:           `https://asterdex.github.io/aster-api-website/spot-v3/account&trades`,
		Retrieved:        "2026-12-14",
		MaxLen:           36,
		Charset:          `^[\.A-Z\:/a-z0-9_-]{1,36}$ (futures)`,
		Note:             `Spot: "orders set with the same newClientOrderId will be rejected unless a previous order has already been filled" (documented). Futures docs only say the id is "unique among open orders" and list no duplicate error (no -4116), hence inferred.`,
		LookupByClientID: false,
	}
}
