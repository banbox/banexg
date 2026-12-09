package banexgtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// WsConn is one accepted client connection; writes are serialized.
type WsConn struct {
	c  *websocket.Conn
	mu sync.Mutex
}

func (c *WsConn) write(typ int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.c.WriteMessage(typ, data)
}

// Text pushes a text frame to the client.
func (c *WsConn) Text(s string) error { return c.write(websocket.TextMessage, []byte(s)) }

// Binary pushes a binary frame to the client.
func (c *WsConn) Binary(b []byte) error { return c.write(websocket.BinaryMessage, b) }

// WsStub is a websocket server that records the frames it receives.
type WsStub struct {
	URL string // ws://host, without path
	// OnConnect runs for every new connection before reading; set it before the client connects.
	OnConnect func(c *WsConn, r *http.Request)
	onMsg     func(c *WsConn, msg []byte)
	mu        sync.Mutex
	msgs      []string
	read      int
	conns     []*WsConn
}

// NewWs starts the server. onMsg (may be nil) runs for every frame received and may answer through c; to push on a
// schedule use Send or OnConnect.
func NewWs(t testing.TB, onMsg func(c *WsConn, msg []byte)) *WsStub {
	t.Helper()
	s := &WsStub{onMsg: onMsg}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer raw.Close()
		c := &WsConn{c: raw}
		s.mu.Lock()
		s.conns = append(s.conns, c)
		s.mu.Unlock()
		if s.OnConnect != nil {
			s.OnConnect(c, r)
		}
		for {
			_, msg, err := raw.ReadMessage()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, string(msg))
			s.mu.Unlock()
			if s.onMsg != nil {
				s.onMsg(c, msg)
			}
		}
	}))
	t.Cleanup(srv.Close)
	s.URL = "ws" + strings.TrimPrefix(srv.URL, "http")
	return s
}

// Msgs returns every frame received so far.
func (s *WsStub) Msgs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.msgs...)
}

// Next waits for the next frame not yet returned by Next.
func (s *WsStub) Next(t testing.TB) string {
	t.Helper()
	WaitFor(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.read < len(s.msgs)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.read++
	return s.msgs[s.read-1]
}

// Conns is the number of connections accepted so far (more than 1 proves a reconnect).
func (s *WsStub) Conns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// Conn waits for the first connection and returns the latest one.
func (s *WsStub) Conn(t testing.TB) *WsConn {
	t.Helper()
	WaitFor(t, func() bool { return s.Conns() > 0 })
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[len(s.conns)-1]
}

// Send pushes a text frame on the latest connection.
func (s *WsStub) Send(t testing.TB, text string) {
	t.Helper()
	if err := s.Conn(t).Text(text); err != nil {
		t.Fatal(err)
	}
}

// Drop closes the latest connection so that the client has to reconnect.
func (s *WsStub) Drop(t testing.TB) {
	t.Helper()
	_ = s.Conn(t).c.Close()
}
