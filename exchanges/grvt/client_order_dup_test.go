package grvt

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "2012", mapHTTPError(nil, 400, `{"code":2012,"message":"Client Order ID overlaps with existing active order","status":400}`))
}
