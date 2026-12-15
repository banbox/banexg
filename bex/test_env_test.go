package bex

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// testEnvKinds is the declared test environment of every registered venue: the hosts kind, or "" for none (the
// constructor refuses OptEnv "test" with CodeSandboxNotSupport). A venue appears here on purpose; adding one to the
// registry fails TestTestEnvKindsAreDeclared until its row is written.
var testEnvKinds = map[string]string{
	"alpaca": "hosts", "aster": "hosts", "backpack": "", "binance": "hosts", "bingx": "hosts", "bitget": "header",
	"bybit": "hosts", "china": "", "coinbase": "hosts", "cryptocom": "hosts", "ctrader": "hosts", "databento": "",
	"deribit": "hosts", "dydx": "hosts", "edgex": "", "eodhd": "", "extended": "hosts", "gate": "hosts", "grvt": "hosts",
	"htx": "", "hyperliquid": "hosts", "ig": "hosts", "kis": "hosts", "kraken": "hosts", "kucoin": "", "lighter": "hosts",
	"longbridge": "", "massive": "", "mexc": "", "oanda": "hosts", "okx": "header", "pacifica": "hosts", "paradex": "hosts",
	"saxo": "hosts", "tiger": "", "tqsdk": "account", "tradovate": "hosts", "tushare": "", "ustreasury": "", "webull": "hosts",
	"zerodha": "",
}

func hostsOf(v banexg.Venue) *banexg.ExgHosts {
	return v.(interface{ GetExg() *banexg.Exchange }).GetExg().Hosts
}

func TestTestEnvKindsAreDeclared(t *testing.T) {
	var names []string
	for _, e := range Find[banexg.Venue]() {
		names = append(names, e.Name)
		want, ok := testEnvKinds[e.Name]
		if !ok {
			t.Errorf("%s: declare its test environment in testEnvKinds", e.Name)
			continue
		}
		desc, err := Describe(e.Name)
		if err != nil {
			t.Fatal(err)
		}
		v, newErr := New(e.Name, map[string]interface{}{banexg.OptEnv: "test"})
		if want == "" {
			if newErr == nil || newErr.Code != errs.CodeSandboxNotSupport || desc.TestEnv || desc.TestKind != "" {
				t.Errorf("%s: a venue without a test environment must refuse OptEnv test with SandboxNotSupport (err=%v testEnv=%v kind=%q)", e.Name, newErr, desc.TestEnv, desc.TestKind)
			}
			continue
		}
		if newErr != nil || !desc.TestEnv || desc.TestKind != want {
			t.Errorf("%s: want a %s test environment, got err=%v testEnv=%v kind=%q", e.Name, want, newErr, desc.TestEnv, desc.TestKind)
			continue
		}
		v.Close()
	}
	for name := range testEnvKinds {
		if !slices.Contains(names, name) {
			t.Errorf("testEnvKinds names %q which is not registered", name)
		}
	}
}

// A test host never repeats a production host of the same key, except for the venues that declare how else the
// session is separated (header, simulated account), and then the test session carries the separation.
func TestTestHostsNeverRepeatProduction(t *testing.T) {
	shared := map[string]map[string]bool{ // venue -> host keys the test environment legitimately shares with production
		"alpaca": {"data": true, "ws_data": true}, "bingx": {"ws_spot": true}, "coinbase": {"ws": true, "ws_user": true},
		"kis": {"master": true}, "tradovate": {"md": true}, "kraken": {},
	}
	for name, kind := range testEnvKinds {
		if kind != banexg.TestKindHosts {
			continue
		}
		v, err := New(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		h := hostsOf(v)
		same := 0
		for key, host := range h.Test {
			if host == h.Prod[key] && host != "" {
				if !shared[name][key] {
					t.Errorf("%s: test host %q repeats the production host %q", name, key, host)
				}
				same++
			}
		}
		if same == len(h.Test) {
			t.Errorf("%s: no test host differs from production", name)
		}
		v.Close()
	}
}

type recordingTransport struct {
	mu    sync.Mutex
	calls []*http.Request
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req.Clone(context.Background()))
	r.mu.Unlock()
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
}

// hostSet is the set of URL hosts of the host values (websocket and REST), empty values skipped.
func hostSet(values map[string]string) map[string]bool {
	res := map[string]bool{}
	for _, raw := range values {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			res[u.Host] = true
		}
	}
	return res
}

// requestHosts sends every REST endpoint of a venue session through a recording transport and returns the hosts
// reached, and the credential header values seen per host.
func requestHosts(t *testing.T, name, env string) (hosts map[string]bool, headers []http.Header) {
	t.Helper()
	mark := "PRODKEY"
	if env == "test" {
		mark = "TESTKEY"
	}
	opts := map[string]interface{}{banexg.OptApiKey: mark, banexg.OptApiSecret: mark + "SECRET", banexg.OptPassword: mark + "PASS",
		banexg.OptAccName: "acc", banexg.OptDumpPath: ""}
	if env != "" {
		opts[banexg.OptEnv] = env
	}
	v, err := New(name, opts)
	if err != nil {
		t.Fatalf("%s env=%q: %v", name, env, err)
	}
	defer v.Close()
	exg := v.(interface{ GetExg() *banexg.Exchange }).GetExg()
	rec := &recordingTransport{}
	exg.HttpClient = &http.Client{Transport: rec}
	exg.EnableRateLimit = banexg.BoolFalse
	names := make([]string, 0, len(exg.Apis))
	for api := range exg.Apis {
		names = append(names, api)
	}
	sort.Strings(names)
	for _, api := range names {
		// neither read nor write the response cache: the recording transport answers "{}" for production hosts, and a
		// stored "{}" would be served to later real runs of the same host for the cache ttl
		_ = exg.RequestApiRetryAdv(context.Background(), api, map[string]interface{}{}, 0, false, false)
	}
	hosts = map[string]bool{}
	for _, req := range rec.calls {
		hosts[req.URL.Host] = true
		hd := req.Header.Clone()
		hd.Set("X-Test-Url", req.URL.String())
		headers = append(headers, hd)
	}
	return hosts, headers
}

// TestTestSessionNeverReachesProduction sends every REST endpoint of the venues that separate the test environment by
// hosts through an HTTP test transport: a session opened with OptEnv test only reaches the test hosts, a session
// without it only the production hosts, and the credentials of one never appear on the other's hosts.
func TestTestSessionNeverReachesProduction(t *testing.T) {
	for name, kind := range testEnvKinds {
		if kind != banexg.TestKindHosts {
			continue
		}
		t.Run(name, func(t *testing.T) {
			ref, err := New(name, nil)
			if err != nil {
				t.Fatal(err)
			}
			h := hostsOf(ref)
			testHosts, prodHosts := hostSet(h.Test), hostSet(h.Prod)
			ref.Close()
			testOnly, prodOnly := map[string]bool{}, map[string]bool{}
			for host := range testHosts {
				if !prodHosts[host] {
					testOnly[host] = true
				}
			}
			for host := range prodHosts {
				if !testHosts[host] {
					prodOnly[host] = true
				}
			}
			gotTest, testHeaders := requestHosts(t, name, "test")
			gotProd, prodHeaders := requestHosts(t, name, "")
			if len(gotTest) == 0 || len(gotProd) == 0 {
				t.Skipf("%s: no REST request reached the transport (test=%d prod=%d)", name, len(gotTest), len(gotProd))
			}
			for host := range gotTest {
				if prodOnly[host] || !testHosts[host] {
					t.Errorf("a test session reached %s (test hosts %v, production-only hosts %v)", host, keys(testHosts), keys(prodOnly))
				}
			}
			for host := range gotProd {
				if testOnly[host] || !prodHosts[host] {
					t.Errorf("a production session reached %s (production hosts %v, test-only hosts %v)", host, keys(prodHosts), keys(testOnly))
				}
			}
			leak := func(headers []http.Header, other string) {
				for _, hd := range headers {
					for k, vals := range hd {
						for _, val := range vals {
							if strings.Contains(val, other) {
								t.Errorf("a request carries the %s credential in %s", other, k)
							}
						}
					}
				}
			}
			leak(testHeaders, "PRODKEY")
			leak(prodHeaders, "TESTKEY")
		})
	}
}

func keys(m map[string]bool) []string {
	res := make([]string, 0, len(m))
	for k := range m {
		res = append(res, k)
	}
	sort.Strings(res)
	return res
}

// The venues that share the REST host with production (demo header) mark every test request and never a production one.
func TestHeaderTestEnvMarksEveryRequest(t *testing.T) {
	markers := map[string]string{"okx": "x-simulated-trading", "bitget": "paptrading"}
	for name, header := range markers {
		_, testHeaders := requestHosts(t, name, "test")
		_, prodHeaders := requestHosts(t, name, "")
		if len(testHeaders) == 0 || len(prodHeaders) == 0 {
			t.Fatalf("%s: no request reached the transport", name)
		}
		for _, hd := range testHeaders {
			if hd.Get(header) != "1" {
				t.Errorf("%s: a test request lacks %s: 1", name, header)
			}
		}
		for _, hd := range prodHeaders {
			if hd.Get(header) != "" {
				t.Errorf("%s: a production request carries %s", name, header)
			}
		}
	}
	_ = fmt.Sprint
}
