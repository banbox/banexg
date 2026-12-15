package kucoin

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "spot 102426", mapApiError(nil, 400, `{"code":"102426","msg":"Duplicate user-defined unique order ID"}`))
	banexgtest.AssertDuplicateClientID(t, "futures 300018", mapApiError(nil, 400, `{"code":"300018","msg":"clientOid parameter repeated"}`))
	banexgtest.AssertDuplicateClientID(t, "margin 126044", mapApiError(nil, 400, `{"code":"126044","msg":"clientOid duplication"}`))
}
