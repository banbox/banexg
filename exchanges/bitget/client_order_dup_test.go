package bitget

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "uta 25212", newBitgetError("25212", "Duplicate clientOid"))
	banexgtest.AssertDuplicateClientID(t, "classic 43118", newBitgetError("43118", "clientOrderId duplicate"))
	banexgtest.AssertDuplicateClientID(t, "classic 45034", newBitgetError("45034", "clientOid duplicate"))
}
