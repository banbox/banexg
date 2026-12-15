package bybit

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "v5 110072", mapBybitRetCode(110072, "OrderLinkedID is duplicate"))
	banexgtest.AssertDuplicateClientID(t, "spot 170141", mapBybitRetCode(170141, "Duplicate clientOrderId"))
}
