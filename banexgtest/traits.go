package banexgtest

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// AssertClientOrderTraits pins the behaviour fields of a venue's declared traits (Reuse, Scope, Window, Evidence,
// MaxLen, lookup flags) and requires the evidence fields (Source, Retrieved) to be present for every evidence level
// except unknown. Charset and Note are prose and not compared.
func AssertClientOrderTraits(t testing.TB, got, want banexg.ClientOrderTraits) {
	t.Helper()
	pin := func(tr banexg.ClientOrderTraits) banexg.ClientOrderTraits {
		return banexg.ClientOrderTraits{Reuse: tr.Reuse, Scope: tr.Scope, Window: tr.Window, Evidence: tr.Evidence,
			MaxLen: tr.MaxLen, Lookup: tr.Lookup, LookupWindow: tr.LookupWindow, LookupEvidence: tr.LookupEvidence}
	}
	if pin(got) != pin(want) {
		t.Fatalf("traits %+v, want %+v", pin(got), pin(want))
	}
	if got.Evidence != banexg.ClientIDEvidenceUnknown && (got.Source == "" || got.Retrieved == "") {
		t.Fatalf("%s evidence needs Source and Retrieved: %+v", got.Evidence, got)
	}
	if got.LookupEvidence != banexg.ClientIDEvidenceUnknown && (got.LookupSource == "" || got.LookupRetrieved == "") {
		t.Fatalf("%s lookup evidence needs LookupSource and LookupRetrieved: %+v", got.LookupEvidence, got)
	}
}

// AssertDuplicateClientID checks that err is the uniform duplicate-client-order-id error of every adapter.
func AssertDuplicateClientID(t testing.TB, label string, err *errs.Error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: no error, want CodeDuplicateRequest", label)
	}
	if err.Code != errs.CodeDuplicateRequest {
		t.Fatalf("%s: code %d (%v), want CodeDuplicateRequest", label, err.Code, err)
	}
}
