package banexg

import (
	"strings"
	"testing"
)

func TestAccountMarketsKey(t *testing.T) {
	keyOf := func(c *Credential) string {
		e := &Exchange{DefAccName: "a", Accounts: map[string]*Account{"a": {Creds: c}}}
		return e.AccountMarketsKey()
	}
	if k := keyOf(&Credential{UID: "ACC1", ApiKey: "k"}); k != "ACC1" {
		t.Errorf("uid key %q", k)
	}
	k1, k2 := keyOf(&Credential{ApiKey: "token-1", Secret: "topsecret"}), keyOf(&Credential{ApiKey: "token-2", Secret: "topsecret"})
	if k1 == "" || k1 == k2 || k1 != keyOf(&Credential{ApiKey: "token-1", Secret: "topsecret"}) {
		t.Errorf("hash keys %q %q", k1, k2)
	}
	if strings.Contains(k1, "token") || strings.Contains(k1, "secret") {
		t.Errorf("key leaks credentials: %q", k1)
	}
	if k := keyOf(&Credential{}); k != "" {
		t.Errorf("empty credentials key %q", k)
	}
	if k := (&Exchange{DefAccName: "a"}).AccountMarketsKey(); k != "" {
		t.Errorf("no account key %q", k)
	}
}
