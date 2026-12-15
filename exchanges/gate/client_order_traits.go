package gate

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Gate)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: orderIDArg turns ParamClientOrderId into the t- prefixed text used as the order id path, gate/biz_order.go.
func (*Gate) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseUnknown,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceUnknown,
		Source:          `https://github.com/gateio/gateapi-python/blob/master/docs/Order.md`,
		Retrieved:       "2026-12-14",
		MaxLen:          28,
		Charset:         `"t-" prefix + 0-9A-Za-z_-. (28 bytes without prefix)`,
		Note:            `Label REPEATED_CREATION ("Repeated creation") is listed for spot/margin but its trigger is not stated. Lookup by custom id works only for pending orders (futures: 60 seconds after the end).`,
		Lookup:          banexg.ClientLookupOpen,
		LookupEvidence:  banexg.ClientIDEvidenceDocumented,
		LookupSource:    `https://github.com/gateio/gateapi-python/blob/master/docs/SpotApi.md`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `Spot: "Operations based on custom IDs can only be checked in pending orders". Futures: custom ID "can only be checked when the order is in orderbook. finished, it can be checked within 60 seconds after the end of the order" (the changelog says 30 minutes since creation: contradictory).`,
	}
}
