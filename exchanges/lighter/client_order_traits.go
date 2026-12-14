package lighter

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Lighter)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: errors.go maps code 21728 to CodeDuplicateRequest but the Lighter docs meaning of 21728 was not verifiable, so unknown.
// Lookup: FetchOrder falls back to ParamClientOrderId and matches ClientOrderID in open then finished orders, lighter/biz_account.go.
func (*Lighter) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
