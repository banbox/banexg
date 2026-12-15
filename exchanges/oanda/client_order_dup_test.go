package oanda

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "CLIENT_ORDER_ID_ALREADY_EXISTS", mapApiError(nil, 400, `{"orderRejectTransaction":{"type":"MARKET_ORDER_REJECT","rejectReason":"CLIENT_ORDER_ID_ALREADY_EXISTS"},"errorCode":"CLIENT_ORDER_ID_ALREADY_EXISTS","errorMessage":"The client Order ID specified is already assigned to another pending Order"}`))
}
