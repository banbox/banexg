package gate

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
)

var _ banexg.OrderEventCapability = (*Gate)(nil)
var _ banexg.ClientOrderCapability = (*Gate)(nil)
var _ banexg.MarginModeSetter = (*Gate)(nil)

// ParseClientOrderID parses the layout built by BuildClientOrderID:
// t-{hash(botName)6}{orderID12}{random4}; the "t-" prefix is optional.
func (*Gate) ParseClientOrderID(botName, clientID string) int64 {
	clientID = strings.TrimPrefix(clientID, "t-")
	if botName == "" || len(clientID) < 18 || !strings.HasPrefix(clientID, clientOrderNamespace(botName)) {
		return 0
	}
	id, err := strconv.ParseInt(clientID[6:18], 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// BuildClientOrderID returns a Gate `text`: "t-" + 6 char namespace hash + 12 digit order id + 4 digit random.
func (*Gate) BuildClientOrderID(namespace string, orderID int64, _ string, randomize bool) string {
	randNum := 0
	if randomize {
		randNum = rand.Intn(10000)
	}
	return fmt.Sprintf("t-%s%012d%04d", clientOrderNamespace(namespace), orderID, randNum)
}

func clientOrderNamespace(namespace string) string {
	const alphaNum = "0123456789abcdefghijklmnopqrstuvwxyz"
	var hash uint64
	for _, char := range namespace {
		hash = hash*31 + uint64(char)
	}
	result := make([]byte, 6)
	for i := len(result) - 1; i >= 0; i-- {
		result[i] = alphaNum[hash%36]
		hash /= 36
	}
	return string(result)
}
