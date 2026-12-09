package tqsdk

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/gorilla/websocket"
)

// fakeDiff is an in-process Tianqin: OAuth, name service, contract list, broker file and DIFF websockets that
// follow the peek_message / rtn_data protocol of tqsdk-python.
type fakeDiff struct {
	srv   *httptest.Server
	mu    sync.Mutex
	seen  []tree // requests received over websockets (md and td)
	conns []*fakeWs
	// scripted reactions by request aid
	onReq func(c *fakeWs, req tree)
}

type fakeWs struct {
	ws      *websocket.Conn
	kind    string
	mu      sync.Mutex
	peeking bool
	queue   []string // raw patches
}

// push queues a patch (raw JSON, so tests can use NaN) and flushes when the client is waiting.
func (c *fakeWs) push(patches ...string) {
	c.mu.Lock()
	c.queue = append(c.queue, patches...)
	c.flush()
	c.mu.Unlock()
}

func (c *fakeWs) flush() {
	if c.peeking && len(c.queue) > 0 {
		frame := `{"aid":"rtn_data","data":[` + strings.Join(c.queue, ",") + `]}`
		c.queue, c.peeking = nil, false
		_ = c.ws.WriteMessage(websocket.TextMessage, []byte(frame))
	}
}

func fakeJWT() string {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	exp := time.Now().Add(time.Hour).Unix()
	payload, _ := json.Marshal(map[string]interface{}{"exp": exp, "sub": "user-1",
		"grants": map[string]interface{}{"features": []string{"futr"}, "accounts": []string{}}})
	return enc(`{"alg":"none"}`) + "." + enc(string(payload)) + ".sig"
}

func newFakeDiff(t *testing.T) *fakeDiff {
	t.Helper()
	f := &fakeDiff{}
	up := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/realms/shinnytech/protocol/openid-connect/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") == "password" && r.Form.Get("password") != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Invalid user credentials"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": fakeJWT(), "refresh_token": "r"})
	})
	mux.HandleFunc("/ns", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"mdurl":"` + strings.Replace(f.srv.URL, "http", "ws", 1) + `/md"}`))
	})
	mux.HandleFunc("/t/md/symbols/latest.json", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := os.ReadFile("testdata/symbols_sample.json")
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("/shinny_chinese_holiday.json", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := os.ReadFile("testdata/holidays.json")
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("/快期模拟.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"快期模拟":{"trade_environment":"simulation","category":["XQ","TQ"],"url":"` +
			strings.Replace(f.srv.URL, "http", "ws", 1) + `/td"}}`))
	})
	wsHandler := func(kind string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			c := &fakeWs{ws: ws, kind: kind}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			go func() {
				defer ws.Close()
				for {
					_, data, err := ws.ReadMessage()
					if err != nil {
						return
					}
					var req tree
					if json.Unmarshal(data, &req) != nil {
						continue
					}
					if req["aid"] == "peek_message" {
						c.mu.Lock()
						c.peeking = true
						c.flush()
						c.mu.Unlock()
						continue
					}
					f.mu.Lock()
					f.seen = append(f.seen, req)
					cb := f.onReq
					f.mu.Unlock()
					if cb != nil {
						cb(c, req)
					}
				}
			}()
		}
	}
	mux.HandleFunc("/md", wsHandler("md"))
	mux.HandleFunc("/td", wsHandler("td"))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// requests returns the received requests with the given aid.
func (f *fakeDiff) requests(aid string) []tree {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []tree
	for _, r := range f.seen {
		if r["aid"] == aid {
			res = append(res, r)
		}
	}
	return res
}

func (f *fakeDiff) exchange(t *testing.T, extra map[string]interface{}) *TqSdk {
	t.Helper()
	hosts := map[string]string{}
	for _, k := range []string{HostAuth, HostNs, HostSymbols, HostFiles} {
		hosts[k] = f.srv.URL
	}
	opts := map[string]interface{}{
		banexg.OptApiKey: "tester", banexg.OptApiSecret: "pw", banexg.OptEnv: "test", banexg.OptHosts: hosts,
	}
	opts[OptWithExpired] = true
	for k, v := range extra {
		opts[k] = v
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// loadedExg is an exchange whose markets come from the contract sample.
func loadedExg(t *testing.T) *TqSdk {
	t.Helper()
	exg := newFakeDiff(t).exchange(t, nil)
	if _, err := exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	return exg
}

func (e *TqSdk) mustMarket(t *testing.T, symbol string) *banexg.Market {
	t.Helper()
	m, err := e.GetMarket(symbol)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
