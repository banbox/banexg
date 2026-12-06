package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestNormalizeMarginMode(t *testing.T) {
	for in, want := range map[string]string{"cross": MarginCross, " CROSSED ": MarginCross, "Isolated": MarginIsolated, "isolated_margin": MarginIsolated} {
		got, err := NormalizeMarginMode(in)
		if err != nil || got != want {
			t.Fatalf("%q => %q, %v", in, got, err)
		}
	}
	if _, err := NormalizeMarginMode("follow"); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
}
