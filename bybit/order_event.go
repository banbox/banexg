package bybit

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
)

var _ banexg.OrderEventCapability = (*Bybit)(nil)
var _ banexg.ClientOrderCapability = (*Bybit)(nil)

// ParseClientOrderID parses Bybit's {botName}_{orderID}_... format.
func (*Bybit) ParseClientOrderID(botName, clientID string) int64 {
	if clientID == "" || botName == "" {
		return 0
	}
	prefix := botName + "_"
	if !strings.HasPrefix(clientID, prefix) {
		return 0
	}
	value := clientID[len(prefix):]
	if separator := strings.IndexByte(value, '_'); separator >= 0 {
		value = value[:separator]
	}
	orderID, err := strconv.ParseInt(value, 10, 64)
	if err != nil || orderID <= 0 {
		return 0
	}
	return orderID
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
	if room := bybitMaxClientOrderIDLen - len(prefix); len(clientID) > room {
		clientID = clientID[:max(room, 0)]
	}
	return prefix + clientID
}
