package kucoin

import (
	"github.com/banbox/banexg"
)

var _ banexg.OrderEventCapability = (*KuCoin)(nil)
var _ banexg.ClientOrderCapability = (*KuCoin)(nil)

// ParseClientOrderID parses the layout built by BuildClientOrderID:
// {hash(botName)6}{orderID12}{random4}.
func (*KuCoin) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParseHashedClientOrderID(botName, clientID)
}

// BuildClientOrderID returns a KuCoin clientOid: 6 char namespace hash + 12 digit order id + 4 digit random.
func (*KuCoin) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("", namespace, orderID, randomize)
}
