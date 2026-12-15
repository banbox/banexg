package bex

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

const (
	traitsDoc   = "../docs/error_codes.md"
	traitsBegin = "<!-- client-order-traits:begin -->"
	traitsEnd   = "<!-- client-order-traits:end -->"
)

// traitsTable renders the declared traits of every trading venue as the markdown table of docs/error_codes.md.
func traitsTable(t *testing.T) string {
	t.Helper()
	var sb strings.Builder
	sb.WriteString("| Venue | Repeated client order id | Scope | Evidence | `FetchOrder` by client id (finds) | Max length |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, e := range Find[banexg.OrderTrader]() {
		tr, ok := ClientOrderTraitsOf(e.Name)
		if !ok {
			t.Errorf("%s trades but declares no ClientOrderTraits", e.Name)
			continue
		}
		reuse := string(tr.Reuse)
		if reuse == "" {
			reuse = "unknown"
		}
		scope := string(tr.Scope)
		if tr.Scope == banexg.ClientIDScopeWindow {
			scope = "window " + tr.Window.String()
		}
		if scope == "" {
			scope = "-"
		}
		lookup := string(tr.Lookup)
		if lookup == "" {
			lookup = "unknown"
		}
		if tr.Lookup == banexg.ClientLookupAny {
			lookup += ", retention " + fmtWindow(tr.LookupWindow)
		}
		if tr.Lookup != banexg.ClientLookupUnknown {
			lookup += " (" + string(tr.LookupEvidence) + ")"
		}
		maxLen := "-"
		if tr.MaxLen > 0 {
			maxLen = fmt.Sprint(tr.MaxLen)
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s | %s |\n", e.Name, reuse, scope, tr.Evidence, lookup, maxLen)
	}
	sb.WriteString("\n" + traitsCounts(t) + "\n")
	return sb.String()
}

// fmtWindow renders a retention window in whole days when it is one ("7d"), else as a Go duration.
func fmtWindow(d time.Duration) string {
	switch {
	case d == banexg.LookupWindowUnlimited:
		return "unlimited"
	case d == 0:
		return "not stated"
	}
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	return d.String()
}

// traitsCounts summarises how many trading venues declare each value of the lookup and evidence fields.
func traitsCounts(t *testing.T) string {
	t.Helper()
	reuse, lookup := map[banexg.ClientIDEvidence]int{}, map[banexg.ClientIDEvidence]int{}
	finds := map[string]int{}
	for _, e := range Find[banexg.OrderTrader]() {
		tr, _ := ClientOrderTraitsOf(e.Name)
		reuse[tr.Evidence]++
		lookup[tr.LookupEvidence]++
		name := string(tr.Lookup)
		if name == "" {
			name = "unknown"
		}
		finds[name]++
	}
	ev := func(m map[banexg.ClientIDEvidence]int) string {
		return fmt.Sprintf("documented %d, inferred %d, unknown %d", m[banexg.ClientIDEvidenceDocumented],
			m[banexg.ClientIDEvidenceInferred], m[banexg.ClientIDEvidenceUnknown])
	}
	return fmt.Sprintf("Evidence of the repeated-id rule: %s. Lookup by client id: any %d, unspecified %d, open %d, none %d, unknown %d; evidence of the lookup: %s.",
		ev(reuse), finds["any"], finds["unspecified"], finds["open"], finds["none"], finds["unknown"], ev(lookup))
}

// Every trading venue declares its client order id behavior, and docs/error_codes.md shows exactly the declared
// values (regenerate with UPDATE_DOCS=1 go test ./bex -run TestClientOrderTraitsDoc).
func TestClientOrderTraitsDoc(t *testing.T) {
	want := traitsTable(t)
	raw, err := os.ReadFile(traitsDoc)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	i, j := strings.Index(doc, traitsBegin), strings.Index(doc, traitsEnd)
	if i < 0 || j < i {
		t.Fatalf("%s lacks the %s ... %s block", traitsDoc, traitsBegin, traitsEnd)
	}
	got := doc[i+len(traitsBegin)+1 : j]
	if got == want {
		return
	}
	if os.Getenv("UPDATE_DOCS") == "1" {
		out := doc[:i+len(traitsBegin)+1] + want + doc[j:]
		if err := os.WriteFile(traitsDoc, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("docs/error_codes.md traits table is stale; run UPDATE_DOCS=1 go test ./bex -run TestClientOrderTraitsDoc\nwant:\n%s", want)
}

func TestClientOrderTraitsValuesAreKnown(t *testing.T) {
	valid := map[banexg.ClientIDReuse]bool{banexg.ClientIDReuseUnknown: true, banexg.ClientIDReuseRejected: true,
		banexg.ClientIDReuseIdempotent: true, banexg.ClientIDReuseDuplicate: true, banexg.ClientIDReuseNone: true}
	for _, e := range Find[banexg.OrderTrader]() {
		if tr, _ := ClientOrderTraitsOf(e.Name); !valid[tr.Reuse] {
			t.Errorf("%s: invalid Reuse %q", e.Name, tr.Reuse)
		}
	}
	if _, ok := ClientOrderTraitsOf("no-such-venue"); ok {
		t.Error("unknown venue must report no traits")
	}
}

// Every trading venue states its evidence level; `documented` and `inferred` carry a source URL and retrieval date,
// `unknown` goes with an unknown Reuse and nothing else, and Scope/Window are consistent.
func TestClientOrderTraitsEvidence(t *testing.T) {
	date := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	for _, e := range Find[banexg.OrderTrader]() {
		tr, ok := ClientOrderTraitsOf(e.Name)
		if !ok {
			continue
		}
		switch tr.Evidence {
		case banexg.ClientIDEvidenceDocumented, banexg.ClientIDEvidenceInferred:
			if tr.Reuse == banexg.ClientIDReuseUnknown {
				t.Errorf("%s: %s evidence with unknown Reuse", e.Name, tr.Evidence)
			}
			if !strings.HasPrefix(tr.Source, "https://") {
				t.Errorf("%s: %s evidence needs an https Source, got %q", e.Name, tr.Evidence, tr.Source)
			}
			if !date.MatchString(tr.Retrieved) {
				t.Errorf("%s: Retrieved %q is not YYYY-MM-DD", e.Name, tr.Retrieved)
			}
		case banexg.ClientIDEvidenceUnknown:
			if tr.Reuse != banexg.ClientIDReuseUnknown || tr.Scope != banexg.ClientIDScopeUnknown {
				t.Errorf("%s: unknown evidence must come with unknown Reuse and Scope: %+v", e.Name, tr)
			}
		default:
			t.Errorf("%s: missing or invalid Evidence %q", e.Name, tr.Evidence)
		}
		if tr.Reuse == banexg.ClientIDReuseNone && tr.Evidence == banexg.ClientIDEvidenceUnknown {
			t.Errorf("%s: Reuse none must be documented or inferred", e.Name)
		}
		if (tr.Scope == banexg.ClientIDScopeWindow) != (tr.Window > 0) {
			t.Errorf("%s: Window %v does not match Scope %q", e.Name, tr.Window, tr.Scope)
		}
		checkLookupTraits(t, e.Name, tr)
		if tr.Reuse != banexg.ClientIDReuseRejected && tr.Reuse != banexg.ClientIDReuseIdempotent && tr.ResendDetectable() {
			t.Errorf("%s: ResendDetectable with Reuse %q", e.Name, tr.Reuse)
		}
	}
}

func TestResendDetectable(t *testing.T) {
	doc := banexg.ClientIDEvidenceDocumented
	cases := []struct {
		name string
		tr   banexg.ClientOrderTraits
		want bool
	}{
		{"documented forever rejected", banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, Scope: banexg.ClientIDScopeForever, Evidence: doc}, true},
		{"documented window idempotent", banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseIdempotent, Scope: banexg.ClientIDScopeWindow, Window: time.Hour, Evidence: doc}, true},
		{"open orders only", banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, Scope: banexg.ClientIDScopeOpen, Evidence: doc}, false},
		{"inferred", banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, Scope: banexg.ClientIDScopeForever, Evidence: banexg.ClientIDEvidenceInferred}, false},
		{"duplicate", banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseDuplicate, Evidence: doc}, false},
		{"unknown scope", banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseRejected, Evidence: doc}, false},
		{"zero value", banexg.ClientOrderTraits{}, false},
	}
	for _, c := range cases {
		if got := c.tr.ResendDetectable(); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

// checkLookupTraits enforces the lookup invariants: an unknown Lookup goes with unknown evidence and nothing else, every
// other value carries documented/inferred evidence with an https source and a date, and the retention window only
// belongs to ClientLookupAny.
func checkLookupTraits(t *testing.T, name string, tr banexg.ClientOrderTraits) {
	t.Helper()
	date := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	switch tr.Lookup {
	case banexg.ClientLookupUnknown:
		if tr.LookupEvidence != banexg.ClientIDEvidenceUnknown || tr.LookupWindow != 0 {
			t.Errorf("%s: unknown Lookup must have unknown evidence and no window: %+v", name, tr)
		}
		if tr.LookupNote == "" {
			t.Errorf("%s: unknown Lookup needs a LookupNote saying whether the adapter or the documentation is the gap", name)
		}
		return
	case banexg.ClientLookupNone, banexg.ClientLookupOpen, banexg.ClientLookupUnspecified, banexg.ClientLookupAny:
	default:
		t.Errorf("%s: invalid Lookup %q", name, tr.Lookup)
		return
	}
	if tr.LookupEvidence != banexg.ClientIDEvidenceDocumented && tr.LookupEvidence != banexg.ClientIDEvidenceInferred {
		t.Errorf("%s: Lookup %q needs documented or inferred evidence, got %q", name, tr.Lookup, tr.LookupEvidence)
	}
	if !strings.HasPrefix(tr.LookupSource, "https://") || !date.MatchString(tr.LookupRetrieved) {
		t.Errorf("%s: lookup evidence needs an https LookupSource and a YYYY-MM-DD LookupRetrieved: %q %q", name, tr.LookupSource, tr.LookupRetrieved)
	}
	if tr.LookupWindow < 0 && tr.LookupWindow != banexg.LookupWindowUnlimited {
		t.Errorf("%s: invalid LookupWindow %v", name, tr.LookupWindow)
	}
	if tr.LookupWindow == banexg.LookupWindowUnlimited && tr.LookupEvidence != banexg.ClientIDEvidenceDocumented {
		t.Errorf("%s: unlimited retention must be documented, got %q", name, tr.LookupEvidence)
	}
	if tr.LookupWindow != 0 && tr.Lookup != banexg.ClientLookupAny {
		t.Errorf("%s: LookupWindow %v with Lookup %q", name, tr.LookupWindow, tr.Lookup)
	}
	if tr.CanLookupByClientID() != (tr.Lookup != banexg.ClientLookupNone) {
		t.Errorf("%s: CanLookupByClientID disagrees with Lookup", name)
	}
}

func TestNotFoundProvesAbsent(t *testing.T) {
	doc, inf := banexg.ClientIDEvidenceDocumented, banexg.ClientIDEvidenceInferred
	cases := []struct {
		name string
		tr   banexg.ClientOrderTraits
		age  time.Duration
		want bool
	}{
		{"documented any, retention not stated", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupAny, LookupEvidence: doc}, time.Minute, false},
		{"documented any, unlimited", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupAny, LookupWindow: banexg.LookupWindowUnlimited, LookupEvidence: doc}, 900 * 24 * time.Hour, true},
		{"inferred any, unlimited", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupAny, LookupWindow: banexg.LookupWindowUnlimited, LookupEvidence: inf}, time.Minute, false},
		{"documented any, inside window", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupAny, LookupWindow: 8 * time.Hour, LookupEvidence: doc}, 8 * time.Hour, true},
		{"documented any, beyond window", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupAny, LookupWindow: 8 * time.Hour, LookupEvidence: doc}, 26 * time.Hour, false},
		{"inferred any", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupAny, LookupEvidence: inf}, time.Minute, false},
		{"open only", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupOpen, LookupEvidence: doc}, time.Minute, false},
		{"unspecified", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupUnspecified, LookupEvidence: doc}, time.Minute, false},
		{"none", banexg.ClientOrderTraits{Lookup: banexg.ClientLookupNone, LookupEvidence: doc}, time.Minute, false},
		{"zero value", banexg.ClientOrderTraits{}, time.Minute, false},
	}
	for _, c := range cases {
		if got := c.tr.NotFoundProvesAbsent(c.age); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	for lookup, want := range map[banexg.ClientLookup]bool{banexg.ClientLookupOpen: true, banexg.ClientLookupUnspecified: true,
		banexg.ClientLookupAny: true, banexg.ClientLookupNone: false, banexg.ClientLookupUnknown: false} {
		if got := (banexg.ClientOrderTraits{Lookup: lookup}).CanLookupByClientID(); got != want {
			t.Errorf("CanLookupByClientID(%q) = %v, want %v", lookup, got, want)
		}
	}
}
