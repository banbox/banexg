package bingx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// Duplicate client order id answers of the official error tables map to the uniform CodeDuplicateRequest.
func TestDuplicateClientOrderIDError(t *testing.T) {
	banexgtest.AssertDuplicateClientID(t, "swap 101481", bodyError(&banexg.Entry{}, `{"code":101481,"msg":"The clientOrderID has already been used. Use a unique clientOrderID for each new order.","data":{}}`))
}
