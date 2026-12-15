package kucoin

import (
	"github.com/banbox/banexg"
)

var _ banexg.ClientOrderTraitsCapability = (*KuCoin)(nil)

// ClientOrderTraits declares the venue's client order id facts (it does not read the receiver); sources and
// evidence level are in the fields, retrieved 2026-12-14.
// Lookup: orderRequest uses the byClientOid endpoints for spot and futures when id is empty, kucoin/biz_order.go.
func (*KuCoin) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{
		Reuse:            banexg.ClientIDReuseRejected,
		Scope:            banexg.ClientIDScopeUnknown,
		Evidence:         banexg.ClientIDEvidenceInferred,
		Source:           `https://www.kucoin.com/docs-new/error-code/spot`,
		Retrieved:        "2026-12-14",
		MaxLen:           40,
		Charset:          `letters, digits, underscore, dash`,
		Note:             `Official error tables: spot 102426 "Duplicate user-defined unique order ID"; futures 300018 "clientOid parameter repeated" (https://www.kucoin.com/docs-new/error-code/futures); margin 400754/126044 "clientOid duplication". Add-order text: "Please do not initiate requests using the same clientOid." Scope not stated; spot by-clientOid lookup keeps cancelled orders 2 days and filled 7 days.`,
		LookupByClientID: true,
	}
}
