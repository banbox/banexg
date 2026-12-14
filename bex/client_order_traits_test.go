package bex

import (
	"fmt"
	"os"
	"strings"
	"testing"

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
	sb.WriteString("| Venue | Repeated client order id | `FetchOrder` by client id |\n| --- | --- | --- |\n")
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
		fmt.Fprintf(&sb, "| %s | %s | %v |\n", e.Name, reuse, map[bool]string{true: "yes", false: "no"}[tr.LookupByClientID])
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
