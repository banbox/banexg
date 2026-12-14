package bex

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/banbox/banexg"
)

var supportRow = regexp.MustCompile("^\\| \\[`(\\w+)`\\]\\([^)]*\\) \\| .*? \\| (.*?) \\| (.*) \\|$")

// docs/support.md is the human table; the registry is what banbot reads. They must say the same.
func TestVerificationMatchesSupportDoc(t *testing.T) {
	raw, err := os.ReadFile("../docs/support.md")
	if err != nil {
		t.Fatal(err)
	}
	levels := map[string]string{"testnet/paper trading verified": banexg.VerifyTestnet, "partly verified": banexg.VerifyPartly,
		"not live-verified": banexg.VerifyNone, "data only": banexg.VerifyNotApplicable, "local only": banexg.VerifyNotApplicable}
	seen := map[string]bool{}
	for _, line := range regexp.MustCompile("\r?\n").Split(string(raw), -1) {
		m := supportRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		level := regexp.MustCompile(`\*`).ReplaceAllString(m[2], "")
		want, ok := levels[level]
		if !ok {
			t.Fatalf("%s: unknown level %q in docs/support.md", m[1], level)
		}
		gotLevel, gotScope := VerificationOf(m[1])
		if gotLevel != want || gotScope != m[3] {
			t.Errorf("%s: registry (%s, %q) differs from docs/support.md (%s, %q)", m[1], gotLevel, gotScope, want, m[3])
		}
		seen[m[1]] = true
	}
	for name := range newExgs {
		if !seen[name] {
			t.Errorf("registered venue %s has no verification row in docs/support.md", name)
		}
	}
	if len(verification) != len(newExgs) {
		t.Errorf("verification table has %d entries for %d venues", len(verification), len(newExgs))
	}
}

func TestDescribeFillsVenueFacts(t *testing.T) {
	d, err := Describe("kucoin")
	if err != nil {
		t.Fatal(err)
	}
	if d.TestEnv || d.Verification != banexg.VerifyNone || len(d.Markets) == 0 {
		t.Fatalf("kucoin: %+v", d)
	}
	if d, _ = Describe("okx"); !d.TestEnv || d.Verification != banexg.VerifyTestnet {
		t.Fatalf("okx: %+v", d)
	}
}

// AccountMarkets is what an account check probes: the adapter's own declaration, else its default market types.
func TestDescribeAccountMarkets(t *testing.T) {
	d, err := Describe("binance")
	if err != nil || !slices.Equal(d.AccountMarkets, []string{banexg.MarketSpot, banexg.MarketMargin, banexg.MarketLinear, banexg.MarketInverse}) {
		t.Fatalf("binance: %+v %v", d, err)
	}
	if d, _ = Describe("aster"); !slices.Equal(d.AccountMarkets, []string{banexg.MarketSpot, banexg.MarketLinear}) {
		t.Fatalf("aster: %+v", d.AccountMarkets)
	}
	if d, _ = Describe("kucoin"); len(d.AccountMarkets) == 0 || !slices.Equal(d.AccountMarkets, d.Markets) {
		t.Fatalf("kucoin: %v vs %v", d.AccountMarkets, d.Markets)
	}
}
