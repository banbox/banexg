package grvt

import (
	"encoding/json"
	"io"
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

type recorded struct {
	Path   string
	Header http.Header
	Body   map[string]interface{}
}

// stub is an in-process GRVT: REST (login + canned responses) and websocket servers.
type stub struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	reqs     []recorded
	rsp      map[string]func(body map[string]interface{}) (int, string) // path -> response
	logins   int
	wsHeader chan http.Header       // handshake headers of each ws connection
	wsSubs   chan wsSub             // subscribe/unsubscribe requests received
	wsPush   map[string]chan []byte // "market"/"trades" -> frames to send to the current connection
	wsDrop   map[string]chan struct{}
}

type wsSub struct {
	Server string
	Method string
	Stream string
	Sels   []string
}

func newStub(t *testing.T, noTrade bool) (*Grvt, *stub) {
	t.Helper()
	s := &stub{t: t, rsp: map[string]func(map[string]interface{}) (int, string){},
		wsHeader: make(chan http.Header, 8), wsSubs: make(chan wsSub, 64),
		wsPush: map[string]chan []byte{"market": make(chan []byte, 16), "trades": make(chan []byte, 16)},
		wsDrop: map[string]chan struct{}{"market": make(chan struct{}, 4), "trades": make(chan struct{}, 4)}}
	instruments, err := os.ReadFile("testdata/instruments.json")
	if err != nil {
		t.Fatal(err)
	}
	s.rsp["/full/v1/all_instruments"] = func(map[string]interface{}) (int, string) { return 200, string(instruments) }
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/api_key/login", s.login)
	mux.HandleFunc("/full/", s.rest)
	mux.HandleFunc("/ws/market", s.ws("market"))
	mux.HandleFunc("/ws/trades", s.ws("trades"))
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	ws := "ws" + strings.TrimPrefix(s.srv.URL, "http")
	opts := map[string]interface{}{
		banexg.OptApiKey: "key-1", banexg.OptApiSecret: vecKey, banexg.OptUID: vecSub, banexg.OptNoTrade: noTrade,
		banexg.OptHosts: map[string]interface{}{
			HostEdge: s.srv.URL, HostTrades: s.srv.URL, HostMarket: s.srv.URL,
			HostWsMarket: ws + "/ws/market", HostWsTrades: ws + "/ws/trades",
		},
	}
	exg, xerr := New(opts)
	if xerr != nil {
		t.Fatal(xerr)
	}
	exg.ExgInfo.Name = "Grvt-stub-" + t.Name() // markets are cached globally by exchange name
	exg.RateLimit = 1
	t.Cleanup(func() { _ = exg.Close() })
	return exg, s
}

func (s *stub) login(w http.ResponseWriter, r *http.Request) {
	var body map[string]string
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body["api_key"] != "key-1" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"status":"failure","error":"Invalid Credentials"}`) // body captured from the testnet
		return
	}
	if r.Header.Get("Cookie") != "rm=true;" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.logins++
	n := s.logins
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "gravity", Value: "tok" + string(rune('0'+n)), Expires: time.Now().Add(time.Hour)})
	w.Header().Set("X-Grvt-Account-Id", "acct-9")
	_, _ = io.WriteString(w, `{"status":"success"}`)
}

func (s *stub) rest(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.reqs = append(s.reqs, recorded{r.URL.Path, r.Header.Clone(), body})
	fn := s.rsp[r.URL.Path]
	s.mu.Unlock()
	if fn == nil {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"code":1004,"message":"Data Not Found","status":404}`)
		return
	}
	status, out := fn(body)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, out)
}

// reqsOf returns the recorded requests of a path.
func (s *stub) reqsOf(path string) []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []recorded
	for _, r := range s.reqs {
		if r.Path == path {
			res = append(res, r)
		}
	}
	return res
}

func (s *stub) respond(path string, status int, body string) {
	s.mu.Lock()
	s.rsp[path] = func(map[string]interface{}) (int, string) { return status, body }
	s.mu.Unlock()
}

var upgrader = websocket.Upgrader{}

func (s *stub) ws(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		s.wsHeader <- r.Header.Clone()
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				_, data, err := conn.ReadMessage()
				if err != nil {
					return
				}
				var req struct {
					Method string `json:"method"`
					ID     int    `json:"id"`
					Params struct {
						Stream    string   `json:"stream"`
						Selectors []string `json:"selectors"`
					} `json:"params"`
				}
				if json.Unmarshal(data, &req) == nil {
					s.wsSubs <- wsSub{name, req.Method, req.Params.Stream, req.Params.Selectors}
				}
			}
		}()
		for {
			select {
			case frame := <-s.wsPush[name]:
				_ = conn.WriteMessage(websocket.TextMessage, frame)
			case <-s.wsDrop[name]:
				_ = conn.Close()
				<-done
				return
			case <-done:
				return
			}
		}
	}
}

func (s *stub) expectSub(method, stream string) wsSub {
	s.t.Helper()
	select {
	case sub := <-s.wsSubs:
		if sub.Method != method || sub.Stream != stream {
			s.t.Fatalf("got %+v want %s %s", sub, method, stream)
		}
		return sub
	case <-time.After(5 * time.Second):
		s.t.Fatalf("no %s %s request", method, stream)
	}
	return wsSub{}
}
