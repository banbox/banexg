package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestExgHostsSelect(t *testing.T) {
	newHosts := func() *ExgHosts {
		return &ExgHosts{
			Prod: map[string]string{"rest": "prod", "ws": "prod-ws"},
			Test: map[string]string{"rest": "test", "ws": "test-ws"},
			Variants: map[string]map[string]string{
				"demo":     {"rest": "demo"},
				"eea":      {"rest": "eea"},
				"eea-test": {"ws": "eea-test-ws"},
			},
		}
	}
	cases := []struct {
		env, site string
		custom    interface{}
		rest, ws  string
	}{
		{"", "", nil, "prod", "prod-ws"},
		{"prod", "eea", nil, "eea", "prod-ws"},
		{"test", "", nil, "test", "test-ws"},
		{"test", "eea", nil, "test", "eea-test-ws"},
		{"demo", "", nil, "demo", "prod-ws"},
		{"", "eea", map[string]string{"ws": "mine"}, "eea", "mine"},
		{"test", "", map[string]interface{}{"rest": "mine"}, "mine", "test-ws"},
	}
	for _, c := range cases {
		h := newHosts()
		if err := h.Select(c.env, c.site, c.custom); err != nil {
			t.Fatalf("select %q/%q: %v", c.env, c.site, err)
		}
		if h.TestNet != (c.env == "test") || h.GetHost("rest") != c.rest || h.GetHost("ws") != c.ws {
			t.Errorf("select %q/%q: testnet=%v rest=%s ws=%s", c.env, c.site, h.TestNet, h.GetHost("rest"), h.GetHost("ws"))
		}
	}
	for _, c := range [][2]string{{"paper", ""}, {"", "mars"}, {"demo", "eea"}} {
		if err := newHosts().Select(c[0], c[1], nil); err == nil {
			t.Errorf("select %q/%q should fail", c[0], c[1])
		}
	}
}

func TestExgHostsTestEnvKind(t *testing.T) {
	cases := []struct {
		name string
		h    *ExgHosts
		want string
	}{
		{"nil", nil, ""},
		{"no test hosts", &ExgHosts{Prod: map[string]string{"rest": "p"}}, ""},
		{"test repeats production", &ExgHosts{Prod: map[string]string{"rest": "p"}, Test: map[string]string{"rest": "p"}}, ""},
		{"distinct host", &ExgHosts{Prod: map[string]string{"rest": "p"}, Test: map[string]string{"rest": "t"}}, TestKindHosts},
		{"header", &ExgHosts{Prod: map[string]string{"rest": "p"}, Test: map[string]string{"rest": "p"}, TestKind: TestKindHeader}, TestKindHeader},
		{"declared kind without test hosts", &ExgHosts{TestKind: TestKindHeader}, ""},
	}
	for _, c := range cases {
		if got := c.h.TestEnvKind(); got != c.want {
			t.Errorf("%s: kind %q, want %q", c.name, got, c.want)
		}
		err := c.h.Select("test", "", nil)
		if (err == nil) != (c.want != "") {
			t.Errorf("%s: Select(test) err=%v with kind %q", c.name, err, c.want)
		}
		if err != nil && err.Code != errs.CodeSandboxNotSupport {
			t.Errorf("%s: refusal code %v", c.name, err.Code)
		}
	}
}
