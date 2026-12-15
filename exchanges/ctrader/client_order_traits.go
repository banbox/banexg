package ctrader

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*CTrader)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: FetchOrder needs a numeric order id (biz_order.go orderID); the Open API has no query by clientOrderId.
func (*CTrader) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseUnknown,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceUnknown,
		Source:           `https://help.ctrader.com/open-api/messages/`,
		Retrieved:        "2026-12-14",
		MaxLen:           50,
		Note:             `ProtoOANewOrderReq.clientOrderId is "Optional ... similar to FIX ClOrderID. MaxLength = 50"; no uniqueness rule or duplicate error exists in the ProtoOAErrorCode list.`,
		LookupByClientID: false,
	}
}
