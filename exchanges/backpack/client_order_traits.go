package backpack

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Backpack)(nil)

// Reuse: errors.go maps INVALID_CLIENT_REQUEST "Client ID already exists" to CodeDuplicateRequest (backpack_test.go:461).
// Lookup: FetchOrder sends clientId when id is empty (biz_order.go orderRef).
func (*Backpack) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
