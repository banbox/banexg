package cryptocom

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "204 DUPLICATE_CLORDID", mapError(nil, 400, `{"id":1,"method":"private/create-order","code":204,"message":"DUPLICATE_CLORDID"}`))
}
