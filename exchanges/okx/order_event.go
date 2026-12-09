package okx

import "github.com/banbox/banexg"

var _ banexg.OrderEventCapability = (*OKX)(nil)
var _ banexg.ClientOrderCapability = (*OKX)(nil)

// ParseClientOrderID parses the layout of BuildClientOrderID.
func (*OKX) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParseHashedClientOrderID(botName, clientID)
}

// AlgoOrderID returns the canonical ID of the OKX algo order related to a
// triggered order event.
func (*OKX) AlgoOrderID(trade *banexg.MyTrade) string {
	return banexg.CanonicalAlgoID(trade, "algoId", "algoID")
}

// GetOrderEventOrderID returns the canonical ID used by standard orders.
func (e *OKX) GetOrderEventOrderID(trade *banexg.MyTrade) string {
	return e.AlgoOrderID(trade)
}

// BuildClientOrderID keeps OKX's alphanumeric fixed-width clOrdId layout at
// the adapter boundary. OKX does not accept the persisted client suffix.
func (*OKX) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("", namespace, orderID, randomize)
}
