package kraken

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Kraken)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: futures send-order docs say cliOrdId must be globally unique and a repeat gets clientOrderIdAlreadyExist (errors.go), but the
// spot add-order docs only say cl_ord_id identifies an open order and give no repeat behaviour, so unknown.
// Lookup: spot FetchOrder requires the txid; only futures reads cliOrdIds, kraken/biz_order.go FetchOrder, so false overall.
func (*Kraken) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: false}
}
