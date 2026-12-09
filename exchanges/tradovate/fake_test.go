package tradovate

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/gorilla/websocket"
)

var fixture = banexgtest.Fixture

type rest struct {
	Method, Path, Query, Auth, Body string
}

type restRoute func(r rest) (int, string)

// sock is one WebSocket endpoint of the fake: it speaks the frame protocol and answers requests by endpoint.
type sock struct {
	mu     sync.Mutex
	conn   *websocket.Conn
	wmu    sync.Mutex
	reqs   []string // "endpoint|id|body"
	hb     int
	routes map[string]func(id, body string) []string
	conns  int
}

// fake is a Tradovate REST + WebSocket server.
type fake struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	rest   []rest
	routes map[string]restRoute // "METHOD path"
	user   *sock
	md     *sock
	logins atomic.Int32
}

func okFrame(id string, d string) string {
	if d == "" {
		d = "{}"
	}
	return fmt.Sprintf(`a[{"s":200,"i":%s,"d":%s}]`, id, d)
}

func newSock() *sock { return &sock{routes: map[string]func(id, body string) []string{}} }

func (s *sock) handler(up *websocket.Upgrader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conn = c
		s.conns++
		s.mu.Unlock()
		s.send("o")
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			text := string(data)
			if text == "[]" {
				s.mu.Lock()
				s.hb++
				s.mu.Unlock()
				continue
			}
			parts := strings.SplitN(text, "\n", 4)
			if len(parts) < 4 {
				continue
			}
			s.mu.Lock()
			s.reqs = append(s.reqs, parts[0]+"|"+parts[1]+"|"+parts[3])
			route := s.routes[parts[0]]
			s.mu.Unlock()
			if route == nil {
				s.send(okFrame(parts[1], ""))
				continue
			}
			for _, f := range route(parts[1], parts[3]) {
				s.send(f)
			}
		}
	}
}

func (s *sock) send(frame string) {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c == nil {
		return
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_ = c.WriteMessage(websocket.TextMessage, []byte(frame))
}

func (s *sock) closeConn() {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (s *sock) requests(endpoint string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []string
	for _, r := range s.reqs {
		if strings.HasPrefix(r, endpoint+"|") {
			res = append(res, r)
		}
	}
	return res
}

// body returns the JSON body of the n-th request of an endpoint.
func (s *sock) body(t *testing.T, endpoint string, n int) map[string]interface{} {
	t.Helper()
	rows := s.requests(endpoint)
	if len(rows) <= n {
		t.Fatalf("request %s #%d missing, got %v", endpoint, n, rows)
	}
	var m map[string]interface{}
	_ = json.Unmarshal([]byte(strings.SplitN(rows[n], "|", 3)[2]), &m)
	return m
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, user: newSock(), md: newSock()}
	exp := time.Now().Add(80 * time.Minute).UTC().Format("2006-01-02T15:04:05.000Z")
	login := func(r rest) (int, string) {
		f.logins.Add(1)
		return 200, fmt.Sprintf(`{"accessToken":"tok%d","mdAccessToken":"md%d","expirationTime":"%s","userId":7}`, f.logins.Load(), f.logins.Load(), exp)
	}
	f.routes = map[string]restRoute{
		"POST /v1/auth/accesstokenrequest": login,
		"GET /v1/auth/renewaccesstoken": func(r rest) (int, string) {
			return 200, fmt.Sprintf(`{"accessToken":"renewed","mdAccessToken":"mdrenewed","expirationTime":"%s","userId":7}`, exp)
		},
		"GET /v1/account/list":                        static(`[{"id":5,"name":"DEMO5","active":true,"closed":false,"readonly":false}]`),
		"GET /v1/product/list":                        static(fixture(t, "products.json")),
		"GET /v1/exchange/list":                       static(fixture(t, "exchanges.json")),
		"GET /v1/currency/list":                       static(fixture(t, "currencies.json")),
		"GET /v1/contractMaturity/ldeps":              static(fixture(t, "maturities.json")),
		"GET /v1/contract/ldeps":                      static(fixture(t, "contracts.json")),
		"GET /v1/order/ldeps":                         static(fixture(t, "orders.json")),
		"GET /v1/orderVersion/ldeps":                  static(fixture(t, "versions.json")),
		"GET /v1/fill/ldeps":                          static(fixture(t, "fills.json")),
		"GET /v1/position/ldeps":                      static(fixture(t, "positions.json")),
		"GET /v1/cashBalance/ldeps":                   static(`[{"id":1,"accountId":5,"currencyId":1,"amount":50000}]`),
		"POST /v1/cashBalance/getcashbalancesnapshot": static(fixture(t, "snapshot.json")),
		"POST /v1/order/placeorder":                   static(`{"orderId":1234}`),
		"POST /v1/order/cancelorder":                  static(`{"orderId":900,"commandId":1}`),
		"POST /v1/order/modifyorder":                  static(`{"orderId":900,"commandId":2}`),
		"GET /v1/order/item": func(r rest) (int, string) {
			return 200, `{"id":900,"accountId":5,"contractId":111,"timestamp":"2026-12-08T10:00:00.000Z","action":"Buy","ordStatus":"Working","clOrdId":"c1"}`
		},
	}
	f.user.routes["user/syncrequest"] = func(id, body string) []string {
		return []string{okFrame(id, `{"orders":[],"fills":[{"id":70,"orderId":901,"contractId":111,"qty":1,"price":5001,"active":true}],"users":[{"id":7}]}`)}
	}
	up := &websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", f.user.handler(up))
	mux.HandleFunc("/md", f.md.handler(up))
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		req := rest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"), Body: string(b)}
		f.mu.Lock()
		f.rest = append(f.rest, req)
		route := f.routes[r.Method+" "+r.URL.Path]
		f.mu.Unlock()
		if route == nil {
			http.NotFound(w, r)
			return
		}
		status, body := route(req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func static(body string) restRoute { return func(rest) (int, string) { return 200, body } }

func (f *fake) setRoute(key string, r restRoute) {
	f.mu.Lock()
	f.routes[key] = r
	f.mu.Unlock()
}

func (f *fake) requests(method, path string) []rest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []rest
	for _, r := range f.rest {
		if r.Method == method && r.Path == "/v1/"+path {
			res = append(res, r)
		}
	}
	return res
}

var nameSeq atomic.Int32

func (f *fake) wsURL(path string) string { return "ws" + strings.TrimPrefix(f.srv.URL, "http") + path }

// newExg builds an exchange on the fake. Each exchange gets a unique name: markets are cached per name.
func newExg(t *testing.T, f *fake, extra map[string]interface{}) *Tradovate {
	t.Helper()
	opts := map[string]interface{}{banexg.OptApiKey: "user", banexg.OptPassword: "pw", banexg.OptApiSecret: "sec", OptCid: "123",
		banexg.OptEnv: "test", banexg.OptProxy: "no",
		banexg.OptHosts: map[string]string{HostRest: f.srv.URL + "/v1", HostWs: f.wsURL("/ws"), HostMd: f.wsURL("/md")}}
	for k, v := range extra {
		opts[k] = v
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	exg.MarketsKey = fmt.Sprintf("tradovate-test-%d|%s", nameSeq.Add(1), exg.MarketsKey)
	exg.RateLimit = 1
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

var wait = banexgtest.WaitFor

func recv[T any](t *testing.T, ch chan T) T { return banexgtest.Recv(t, ch) }

func itoa(v int) string     { return strconv.Itoa(v) }
func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
