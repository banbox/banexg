package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestOrderNotFoundErr(t *testing.T) {
	if OrderNotFoundErr(nil) != nil {
		t.Fatal("nil must stay nil")
	}
	if got := OrderNotFoundErr(errs.NewMsg(errs.CodeDataNotFound, "http 404")); got.Code != errs.CodeOrderNotFound {
		t.Fatalf("data-not-found must become order-not-found: %v", got)
	}
	other := errs.NewMsg(errs.CodeRateLimit, "slow down")
	if got := OrderNotFoundErr(other); got != other {
		t.Fatal("other codes pass through")
	}
}
