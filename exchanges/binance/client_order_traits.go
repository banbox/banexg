package binance

import (
	"time"

	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*Binance)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder sends origClientOrderId (options: clientOrderId) and never an empty orderId (biz_order.go FetchOrder).
func (*Binance) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:           banexg.ClientIDReuseRejected,
		Scope:           banexg.ClientIDScopeOpen,
		Evidence:        banexg.ClientIDEvidenceInferred,
		Source:          `https://developers.binance.com/docs/binance-spot-api-docs/rest-api/trading-endpoints`,
		Retrieved:       "2026-12-14",
		MaxLen:          36,
		Charset:         `^[\.A-Z\:/a-z0-9_-]{1,36}$ (futures)`,
		Note:            `Spot (documented): "A unique id among open orders ... accepted only when the previous one is filled, otherwise the order will be rejected" (-2010 "Duplicate order sent."). USD-M futures: scope "unique among open orders" documented, rejection only via error -4116 DUPLICATED_CLIENT_ORDER_ID "clientOrderId is duplicated" (https://developers.binance.com/docs/derivatives/usds-margined-futures/error-code), hence inferred venue-wide.`,
		Lookup:          banexg.ClientLookupAny,
		LookupWindow:    90 * 24 * time.Hour,
		LookupEvidence:  banexg.ClientIDEvidenceInferred,
		LookupSource:    `https://developers.binance.com/docs/derivatives/usds-margined-futures/trade/rest-api/Query-Order`,
		LookupRetrieved: "2026-12-15",
		LookupNote:      `FetchOrder sends origClientOrderId (options: clientOrderId) and no orderId. USD-M/COIN-M: not found when CANCELED or EXPIRED without a fill older than 3 days, or any order older than 90 days; options: the 3-day rule for CANCELED/REJECTED without a fill, no 90-day rule stated. Spot and margin pages state neither scope nor retention, hence inferred venue-wide.`,
	}
}
