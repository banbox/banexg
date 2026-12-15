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
	sb.WriteString("| Venue | Repeated client order id | Scope | Evidence | `FetchOrder` by client id | Max length |\n| --- | --- | --- | --- | --- | --- |\n")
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
		lookup := map[bool]string{true: "yes", false: "no"}[tr.LookupByClientID]
		if tr.LookupByClientID && tr.LookupClosed {
			lookup += ", closed too"
		}
		maxLen := "-"
		if tr.MaxLen > 0 {
			maxLen = fmt.Sprint(tr.MaxLen)
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s | %s |\n", e.Name, reuse, scope, tr.Evidence, lookup, maxLen)
	}
	return sb.String()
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
		if tr.LookupClosed && !tr.LookupByClientID {
			t.Errorf("%s: LookupClosed without LookupByClientID", e.Name)
		}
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
