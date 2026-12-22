package hyperliquid

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

var fixture = banexgtest.Fixture

func fixtureTo(t *testing.T, name string, out interface{}) {
	t.Helper()
	if err := json.Unmarshal([]byte(fixture(t, name)), out); err != nil {
		t.Fatal(err)
	}
}

// fakeServer records requests and answers /info by query type and /exchange with a canned reply.
type fakeServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	info     map[string]string                       // info type -> response body
	infoFn   func(req map[string]interface{}) string // overrides info when it returns a body
	exchange string                                  // response to /exchange
	infoReqs []map[string]interface{}
	exchReqs []string
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{info: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/exchange" {
			f.exchReqs = append(f.exchReqs, string(body))
			io.WriteString(w, f.exchange)
			return
		}
		var req map[string]interface{}
		_ = json.Unmarshal(body, &req)
		f.infoReqs = append(f.infoReqs, req)
		resp, ok := f.info[req["type"].(string)]
		if f.infoFn != nil {
			if page := f.infoFn(req); page != "" {
				resp, ok = page, true
			}
		}
		if !ok {
			http.Error(w, "unexpected info type "+req["type"].(string), 422)
			return
		}
		io.WriteString(w, resp)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) lastExchange(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.exchReqs) == 0 {
		t.Fatal("no exchange request")
	}
	return f.exchReqs[len(f.exchReqs)-1]
}

const testAccount = "0x1234567890123456789012345678901234567890"

// newTestExg creates a signer-enabled exchange against the fake server with fixture markets loaded
// (BTC=0 ETH=1 MATIC=2 kPEPE=3 HPOS=4 perps, PURR/USDC, @1, @107 spot).
func newTestExg(t *testing.T, f *fakeServer, extra map[string]interface{}) *Hyperliquid {
	t.Helper()
	opts := map[string]interface{}{
		banexg.OptHosts:      map[string]interface{}{HostRest: f.srv.URL, HostWs: "ws://127.0.0.1:1/ws"},
		banexg.OptProxy:      "no",
		banexg.OptApiKey:     testAccount,
		banexg.OptApiSecret:  testKey,
		banexg.OptMarketType: banexg.MarketLinear, banexg.OptContractType: banexg.MarketSwap,
		banexg.OptEnv: "test", // testnet: source "b", chain "Testnet"
	}
	for k, v := range extra {
		opts[k] = v
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	exg.EnableRateLimit = banexg.BoolFalse
	t.Cleanup(func() { exg.Close() })
	var pm perpMeta
	var sm spotMeta
	fixtureTo(t, "meta.json", &pm)
	fixtureTo(t, "spotMeta.json", &sm)
	exg.Markets, exg.MarketsById = banexg.MarketMap{}, banexg.MarketArrMap{}
	for _, m := range append(parsePerpMarkets(exg, &pm), parseSpotMarkets(exg, &sm)...) {
		exg.Markets[m.Symbol] = m
		exg.MarketsById[m.ID] = append(exg.MarketsById[m.ID], m)
	}
	return exg
}

func contains(t *testing.T, got string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %q in %s", s, got)
		}
	}
}

// newPageServer answers candleSnapshot/fundingHistory with fn(startTime, endTime) and counts requests.
func newPageServer(t *testing.T, fn func(start, end int64) string, reqs *int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Req       struct{ StartTime, EndTime int64 } `json:"req"`
			StartTime int64                              `json:"startTime"`
			EndTime   int64                              `json:"endTime"`
		}
		_ = json.Unmarshal(body, &req)
		*reqs++
		start, end := req.Req.StartTime, req.Req.EndTime
		if start == 0 {
			start, end = req.StartTime, req.EndTime
		}
		io.WriteString(w, fn(start, end))
	}))
	t.Cleanup(srv.Close)
	return srv
}
