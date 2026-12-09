package kraken

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// An account's futures key of a wrong type must not fall back to the top level key.
func TestFuturesKeyStrict(t *testing.T) {
	exg, err := New(map[string]interface{}{OptFuturesApiKey: "top", OptFuturesSecret: "s", banexg.OptAccCreds: map[string]interface{}{
		"a": map[string]interface{}{banexg.OptApiKey: "k", OptFuturesApiKey: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := exg.futCreds("a"); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("got %v", err)
	}
}
