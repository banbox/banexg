package dydx

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

var fixture = banexgtest.Fixture

// fakeNode answers the Indexer and node REST endpoints from the fixtures and records the requests.
type fakeNode struct {
	srv       *httptest.Server
	mu        sync.Mutex
	height    string
	accSeq    string
	bodies    map[string]string // path -> response, overrides the defaults below
	statuses  map[string]int    // path -> HTTP status of a bodies entry (default 200)
	queries   map[string][]url.Values
	broadcast []string           // decoded tx_bytes (hex-free raw bytes as string)
	txReply   func(n int) string // reply to the n-th broadcast, default success
	handler   func(path string, q url.Values) (string, bool)
}

func newFakeNode(t *testing.T) *fakeNode {
	f := &fakeNode{height: "117060285", accSeq: "17", bodies: map[string]string{}, statuses: map[string]int{}, queries: map[string][]url.Values{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/")
		f.queries[path] = append(f.queries[path], r.URL.Query())
		if text, ok := f.bodies[path]; ok {
			if st := f.statuses[path]; st != 0 {
				w.WriteHeader(st)
			}
			io.WriteString(w, text)
			return
		}
		if f.handler != nil {
			if text, ok := f.handler(path, r.URL.Query()); ok {
				io.WriteString(w, text)
				return
			}
		}
		switch {
		case path == "perpetualMarkets":
			text := fixture(t, "markets.json")
			if tk := r.URL.Query().Get("ticker"); tk != "" {
				var all struct {
					Markets map[string]json.RawMessage `json:"markets"`
				}
				_ = json.Unmarshal([]byte(text), &all)
				text = fmt.Sprintf(`{"markets":{%q:%s}}`, tk, all.Markets[tk])
			}
			io.WriteString(w, text)
		case path == "orderbooks/perpetualMarket/BTC-USD":
			io.WriteString(w, fixture(t, "book.json"))
		case path == "trades/perpetualMarket/BTC-USD":
			io.WriteString(w, fixture(t, "trades.json"))
		case path == "historicalFunding/BTC-USD":
			io.WriteString(w, fixture(t, "funding.json"))
		case path == "perpetualPositions":
			io.WriteString(w, fixture(t, "positions.json"))
		case path == "orders":
			io.WriteString(w, fixture(t, "orders.json"))
		case strings.HasPrefix(path, "orders/c43195c0"):
			io.WriteString(w, fixture(t, "order.json"))
		case strings.HasPrefix(path, "orders/"):
			w.WriteHeader(404)
			io.WriteString(w, `{"errors":[{"msg":"Unable to find order id `+strings.TrimPrefix(path, "orders/")+`"}]}`)
		case path == "fills":
			io.WriteString(w, fixture(t, "fills.json"))
		case strings.HasPrefix(path, "addresses/"):
			io.WriteString(w, fixture(t, "subaccount_pos.json"))
		case strings.HasPrefix(path, "cosmos/auth/v1beta1/account_info/"):
			io.WriteString(w, fmt.Sprintf(`{"info":{"account_number":"4321","sequence":%q}}`, f.accSeq))
		case path == "cosmos/base/tendermint/v1beta1/blocks/latest":
			io.WriteString(w, fmt.Sprintf(`{"block":{"header":{"height":%q}}}`, f.height))
		case path == "cosmos/tx/v1beta1/txs":
			var req struct {
				TxBytes string `json:"tx_bytes"`
				Mode    string `json:"mode"`
			}
			_ = json.Unmarshal(body, &req)
			raw, _ := base64.StdEncoding.DecodeString(req.TxBytes)
			f.broadcast = append(f.broadcast, string(raw))
			if req.Mode != "BROADCAST_MODE_SYNC" {
				t.Errorf("unexpected broadcast mode %q", req.Mode)
			}
			reply := `{"tx_response":{"txhash":"ABC123","code":0,"raw_log":"[]"}}`
			if f.txReply != nil {
				reply = f.txReply(len(f.broadcast))
			}
			io.WriteString(w, reply)
		default:
			http.Error(w, "unexpected path "+path, 422)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeNode) lastQuery(path string) url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	qs := f.queries[path]
	if len(qs) == 0 {
		return nil
	}
	return qs[len(qs)-1]
}

func (f *fakeNode) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries[path])
}

func (f *fakeNode) txs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.broadcast...)
}

// newTestExg creates an exchange on the fake server. The key is the one-off test key of testdata/tx_vectors.json.
func newTestExg(t *testing.T, f *fakeNode, extra map[string]interface{}) *Dydx {
	t.Helper()
	v := loadVectors(t)
	opts := map[string]interface{}{
		banexg.OptHosts:     map[string]interface{}{HostIndexer: f.srv.URL, HostNode: f.srv.URL, HostWs: "ws://127.0.0.1:1/ws"},
		banexg.OptProxy:     "no",
		banexg.OptApiSecret: v.PrivateKey,
	}
	for k, val := range extra {
		opts[k] = val
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	exg.EnableRateLimit = banexg.BoolFalse
	t.Cleanup(func() { exg.Close() })
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg
}

func parseTime(s string) int64 {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t.UnixMilli()
}

func atoi(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}
