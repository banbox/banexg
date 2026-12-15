package pacifica

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "code 36", mapApiError(&banexg.Entry{}, 422, `{"success":false,"data":null,"error":"DUPLICATE_CLIENT_ORDER_ID","code":36}`))
}
