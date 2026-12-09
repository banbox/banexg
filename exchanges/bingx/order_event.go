package bingx

import "github.com/banbox/banexg"

var (
	_ banexg.OrderEventCapability  = (*BingX)(nil)
	_ banexg.ClientOrderCapability = (*BingX)(nil)
)

// ParseClientOrderID parses the layout built by BuildClientOrderID: 6 char namespace hash + 12 digit order id + 4 digit random.
func (*BingX) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParseHashedClientOrderID(botName, clientID)
}

// BuildClientOrderID returns a 22 char lowercase alphanumeric id (BingX allows 40 chars and lowercases swap ids).
func (*BingX) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("", namespace, orderID, randomize)
}
