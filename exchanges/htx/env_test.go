package htx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// HTX has no testnet: env=test must not silently send test keys to production.
func TestEnvTestRejected(t *testing.T) {
	if _, err := New(map[string]interface{}{banexg.OptEnv: "test"}); err == nil || err.Code != errs.CodeSandboxNotSupport {
		t.Fatalf("got %v", err)
	}
}
