package mexc

import (
	"time"

	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*MEXC)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends origClientOrderId (spot) / external_oid (futures), mexc/biz_order.go setOrderRef and MethodFutGetOrderExt.
func (*MEXC) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseUnknown,
		Scope:           banexg.ClientIDScopeUnknown,
		Evidence:        banexg.ClientIDEvidenceUnknown,
		Source:          `https://www.mexc.com/api-docs/futures/error-code`,
		Retrieved:       "2026-12-14",
		MaxLen:          32,
		Charset:         `digits, letters, hyphen, underscore`,
		Note:            `Futures error table lists 2042 "Duplicate order ID" (externalOid) which would be inferred rejected; the spot docs state nothing about repeated newClientOrderId and list no duplicate error, so the venue-wide value is unknown.`,
		Lookup:          banexg.ClientLookupAny,
		LookupWindow:    7 * 24 * time.Hour,
		LookupEvidence:  banexg.ClientIDEvidenceInferred,
		LookupSource:    `https://www.mexc.com/api-docs/spot-v3/spot-account-trade/query-order`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `Spot GET order with origClientOrderId ("up to 7 days"); futures GET order/external/{symbol}/{external_oid} (state 3 filled, 4 canceled) with no stated window. Neither page states the scope outright.`,
	}
}
