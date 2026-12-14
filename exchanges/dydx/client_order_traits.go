package dydx

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Dydx)(nil)

// Reuse: the order id is (subaccount, clientId, flags, clobPair); long-term repeats are rejected (errors.go txMap) but
// short-term repeats can act as replacements, so one value does not hold for both.
// Lookup: FetchOrder reads an Indexer uuid only (biz_account.go FetchOrder).
func (*Dydx) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
