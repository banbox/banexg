package pacifica

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Pacifica)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: errors.go maps business code 36 to CodeDuplicateRequest; the public docs list no code 36, so this rests on the adapter mapping only.
// Lookup: FetchOrder with an empty id uses fetchByClientID (biz_order.go:443-452).
func (*Pacifica) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, LookupByClientID: true}
}
