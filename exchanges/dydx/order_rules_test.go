package dydx

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

// A wrong typed subaccount must not fall back to the default one.
func TestSubaccountStrict(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exg.subnum(map[string]interface{}{ParamSubaccount: "main"}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("got %v", err)
	}
}
