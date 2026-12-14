package tiger

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Tiger)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: user_mark uniqueness is not documented or verified.
// Lookup: FetchOrder parses the numeric id only; readme states the client id is not searchable.
func (*Tiger) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
