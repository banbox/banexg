package tradovate

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Tradovate)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder calls order/item by id only (biz_account.go:272); no ParamClientOrderId handling.
func (*Tradovate) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:          banexg.ClientIDReuseUnknown,
		Scope:          banexg.ClientIDScopeUnknown,
		Evidence:       banexg.ClientIDEvidenceUnknown,
		Source:         `https://docs.ninjatrader.com/api/rest-api-endpoints/orders/place-order`,
		Retrieved:      "2026-12-14",
		MaxLen:         64,
		Charset:        `U+0020 .. U+D7FF`,
		Note:           `placeorder documents only "Cl Ord Id should be no longer than 64" and "Unsupported characters"; no uniqueness rule. AnotherCommandPending is a different condition.`,
		Lookup:         banexg.ClientLookupUnknown,
		LookupEvidence: banexg.ClientIDEvidenceUnknown,
		LookupNote:     `The adapter calls order/item by id only; the public reference lists no parameters and no official client id lookup was found, which is not evidence that none exists.`,
	}
}
