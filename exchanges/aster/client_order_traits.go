package aster

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Aster)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder is Binance's and sends origClientOrderId alone when no order id is given (never an empty orderId).
func (*Aster) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeOpen,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://asterdex.github.io/aster-api-website/spot-v3/account&trades`,
		Retrieved:       "2026-12-14",
		MaxLen:          36,
		Charset:         `^[\.A-Z\:/a-z0-9_-]{1,36}$ (futures)`,
		Note:            `Spot: "orders set with the same newClientOrderId will be rejected unless a previous order has already been filled" (documented). Futures docs only say the id is "unique among open orders" and list no duplicate error (no -4116), hence inferred.`,
		Lookup:          banexg.ClientLookupAny,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://github.com/asterdex/api-docs/blob/master/V3(Recommended)/EN/aster-finance-futures-api-v3.md`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `Retention is not stated in the documentation (no explicit "kept without limit" sentence), so NotFoundProvesAbsent stays false. Futures GET /fapi/v3/order and spot GET /api/v3/order with origClientOrderId alone (orderId is optional; unknown order: -2013 NO_SUCH_ORDER). Only CANCELED or EXPIRED orders without any fill older than 7 days are not returned; FILLED orders have no stated limit.`,
	}
}
