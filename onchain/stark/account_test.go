package stark

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestParseKey(t *testing.T) {
	priv, pub, err := ParseKey("v", " 0x1 ")
	if err != nil || priv.Int64() != 1 || pub.Sign() <= 0 {
		t.Fatalf("%v %v %v", priv, pub, err)
	}
	for secret, code := range map[string]int{"": errs.CodeCredsRequired, "zz": errs.CodeAccKeyError, "0x0": errs.CodeAccKeyError} {
		if _, _, err = ParseKey("v", secret); err == nil || err.Code != code {
			t.Fatalf("%q: %v", secret, err)
		}
	}
}
