package banexg

import (
	"fmt"
	"maps"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (h *ExgHosts) GetHost(key string) string {
	var dict map[string]string
	if h.TestNet {
		dict = h.Test
	} else {
		dict = h.Prod
	}
	return dict[key] // empty when this environment has no such host
}

// TestEnvKind reports how the venue offers a test environment: TestKindHosts when at least one Test host differs
// from the production host of the same key, else the declared TestKind (TestKindHeader, TestKindAccount); empty when
// the venue has none. A Test set that only repeats the production hosts is not a test environment: selecting it
// would reach production.
func (h *ExgHosts) TestEnvKind() string {
	if h == nil || len(h.Test) == 0 {
		return ""
	}
	if h.TestKind != "" {
		return h.TestKind
	}
	for key, host := range h.Test {
		if host != "" && host != h.Prod[key] {
			return TestKindHosts
		}
	}
	return ""
}

// Select picks the active hosts: env chooses production (""/"prod"), "test" or a named variant
// such as "demo"; site layers a regional variant on top; custom (map of host key to url) wins last.
func (h *ExgHosts) Select(env, site string, custom interface{}) *errs.Error {
	if env == "prod" {
		env = ""
	}
	if env == "test" && h.TestEnvKind() == "" {
		// never fall back to the production hosts for a test session
		return errs.NewMsg(errs.CodeSandboxNotSupport, "the venue has no test environment, only production is available")
	}
	if h == nil {
		return nil
	}
	h.TestNet = env == "test"
	hosts := h.Prod
	if h.TestNet {
		hosts = h.Test
	}
	var names []string
	if env != "" && !h.TestNet {
		names = append(names, env)
	}
	if site != "" && env != "" {
		names = append(names, site+"-"+env)
	} else if site != "" {
		names = append(names, site)
	}
	for _, name := range names {
		variant, ok := h.Variants[name]
		if !ok {
			return errs.NewMsg(errs.CodeParamInvalid, "unsupported hosts %q, available: %v", name, utils.KeysOfMap(h.Variants))
		}
		maps.Copy(hosts, variant)
	}
	switch items := custom.(type) {
	case map[string]string:
		maps.Copy(hosts, items)
	case map[string]interface{}:
		for key, val := range items {
			hosts[key] = fmt.Sprint(val)
		}
	}
	return nil
}
