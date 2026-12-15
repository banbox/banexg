package binance

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "spot -2010", newBinanceError(-2010, "Duplicate order sent."))
	banexgtest.AssertDuplicateClientID(t, "futures -4116", newBinanceError(-4116, "clientOrderId is duplicated."))
}
