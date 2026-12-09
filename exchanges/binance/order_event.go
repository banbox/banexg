package binance

import (
	"fmt"
	"math/rand"

	"github.com/banbox/banexg"
)

var _ banexg.OrderEventCapability = (*Binance)(nil)
var _ banexg.ClientOrderCapability = (*Binance)(nil)

// ParseClientOrderID parses Binance's {botName}_{orderID}_... format.
func (*Binance) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParsePrefixedClientOrderID(botName, clientID)
}

// AlgoOrderID returns the canonical ID of the Binance algo order related to
// a triggered order event.
func (*Binance) AlgoOrderID(trade *banexg.MyTrade) string {
	return banexg.CanonicalAlgoID(trade, "algoId", "aid")
}

// GetOrderEventOrderID returns the canonical ID used by standard orders.
func (e *Binance) GetOrderEventOrderID(trade *banexg.MyTrade) string {
	return e.AlgoOrderID(trade)
}

// BuildClientOrderID keeps Binance's underscore-separated layout at the
// adapter boundary. The client ID is an optional persisted suffix.
func (*Binance) BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string {
	if randomize {
		return fmt.Sprintf("%s_%d_%d_%s", namespace, orderID, rand.Intn(1000), clientID)
	}
	return fmt.Sprintf("%s_%d_%s", namespace, orderID, clientID)
}
