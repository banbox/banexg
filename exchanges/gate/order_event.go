package gate

import (
	"strings"

	"github.com/banbox/banexg"
)

var _ banexg.OrderEventCapability = (*Gate)(nil)
var _ banexg.ClientOrderCapability = (*Gate)(nil)
var _ banexg.MarginModeSetter = (*Gate)(nil)

// ParseClientOrderID parses the layout built by BuildClientOrderID:
// t-{hash(botName)6}{orderID12}{random4}; the "t-" prefix is optional.
func (*Gate) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParseHashedClientOrderID(botName, strings.TrimPrefix(clientID, "t-"))
}

// BuildClientOrderID returns a Gate `text`: "t-" + 6 char namespace hash + 12 digit order id + 4 digit random.
func (*Gate) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("t-", namespace, orderID, randomize)
}
