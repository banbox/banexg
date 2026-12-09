package banexg

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

// ClientOrderCapability exposes the adapter-owned client order ID contract.
// Different exchanges impose different character sets and layouts, so the
// caller must not construct these identifiers from an exchange name.
type ClientOrderCapability interface {
	BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string
}

// GetClientOrderCapability returns the optional adapter capability.
func GetClientOrderCapability(exchange interface{}) ClientOrderCapability {
	capability, ok := exchange.(ClientOrderCapability)
	if !ok || capability == nil {
		return nil
	}
	return capability
}

// BuildClientOrderID delegates formatting to an adapter. The boolean reports
// whether the adapter exposes the capability; an empty identifier is valid
// only as the result of an adapter that deliberately returned one.
func BuildClientOrderID(exchange interface{}, namespace string, orderID int64, clientID string, randomize bool) (string, bool) {
	capability := GetClientOrderCapability(exchange)
	if capability == nil {
		return "", false
	}
	return capability.BuildClientOrderID(namespace, orderID, clientID, randomize), true
}

// BuildHashedClientOrderID returns prefix + 6 char namespace hash + 12 digit order id + 4 digit random.
func BuildHashedClientOrderID(prefix, namespace string, orderID int64, randomize bool) string {
	randNum := 0
	if randomize {
		randNum = rand.Intn(10000)
	}
	return fmt.Sprintf("%s%s%012d%04d", prefix, hashClientOrderNamespace(namespace), orderID, randNum)
}

// ParseHashedClientOrderID returns the order id of a client id built by BuildHashedClientOrderID (0 when
// the namespace differs or the id is malformed).
func ParseHashedClientOrderID(botName, clientID string) int64 {
	if botName == "" || len(clientID) < 18 || !strings.HasPrefix(clientID, hashClientOrderNamespace(botName)) {
		return 0
	}
	id, err := strconv.ParseInt(clientID[6:18], 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func hashClientOrderNamespace(value string) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	var hash uint64
	for _, char := range value {
		hash = hash*31 + uint64(char)
	}
	const size = 6
	result := make([]byte, size)
	for i := size - 1; i >= 0; i-- {
		result[i] = alphabet[hash%uint64(len(alphabet))]
		hash /= uint64(len(alphabet))
	}
	return string(result)
}
