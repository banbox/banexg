package tradovate

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Tradovate)(nil)

// ClientOrderTraits declares the client order id behaviour of the venue; it does not read the receiver.
// Reuse: clOrdId duplicate behaviour is not documented or verified (AnotherCommandPending is a different condition).
// Lookup: FetchOrder calls order/item by id only (biz_account.go:272); no ParamClientOrderId handling.
func (*Tradovate) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
