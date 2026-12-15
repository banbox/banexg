package alpaca

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "422 must be unique", mapApiError(nil, 422, `{"code":40010001,"message":"client_order_id must be unique"}`))
}
