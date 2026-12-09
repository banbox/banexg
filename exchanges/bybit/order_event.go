package bybit

import (
	"fmt"
	"math/rand"
	"unicode/utf8"

	"github.com/banbox/banexg"
)

var _ banexg.OrderEventCapability = (*Bybit)(nil)
var _ banexg.ClientOrderCapability = (*Bybit)(nil)

// ParseClientOrderID parses Bybit's {botName}_{orderID}_... format.
func (*Bybit) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParsePrefixedClientOrderID(botName, clientID)
}

// bybitMaxClientOrderIDLen is Bybit's orderLinkId length limit.
const bybitMaxClientOrderIDLen = 36

// BuildClientOrderID keeps Bybit's underscore-separated orderLinkId layout at
// the adapter boundary. The client ID is an optional persisted suffix and is
// truncated so the result fits Bybit's 36-char orderLinkId limit.
func (*Bybit) BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string {
	prefix := fmt.Sprintf("%s_%d_", namespace, orderID)
	if randomize {
		prefix = fmt.Sprintf("%s%d_", prefix, rand.Intn(1000))
	}
	if room := max(bybitMaxClientOrderIDLen-len(prefix), 0); len(clientID) > room {
		for room > 0 && !utf8.RuneStart(clientID[room]) { // never split a rune
			room--
		}
		clientID = clientID[:room]
	}
	return prefix + clientID
}
