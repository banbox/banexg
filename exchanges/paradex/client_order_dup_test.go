package paradex

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "DUPLICATED_CLIENT_ID", mapHTTPError(nil, 400, `{"error":"DUPLICATED_CLIENT_ID","message":"Client ID already used"}`))
}
