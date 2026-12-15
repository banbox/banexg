package htx

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "spot invalid-client-order-id", bodyError(`{"status":"error","err-code":"invalid-client-order-id","err-msg":"The parameter client order id is duplicated (within last 24h) in place or cancel order request","data":null}`))
	banexgtest.AssertDuplicateClientID(t, "swap 1050", bodyError(`{"status":"error","err_code":1050,"err_msg":"Customers order number is repeated. Please try again later.","ts":1603696494714}`))
}
