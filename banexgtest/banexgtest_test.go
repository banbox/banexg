package banexgtest

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/gorilla/websocket"
)

func TestStubRoutesAndLog(t *testing.T) {
	s := NewStub(t, Table("/api", Reply{404, "none"}, Routes{"GET /a": {201, "over"}}, Routes{"GET /a": OK("base"), "POST /b": OK("b")}))
	get := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		req.Header.Set("X-K", "v")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, b := get("GET", "/api/a?x=1", ""); c != 201 || b != "over" {
		t.Fatalf("override: %d %s", c, b)
	}
	if c, b := get("POST", "/api/b", `{"k":1}`); c != 200 || b != "b" {
		t.Fatalf("base: %d %s", c, b)
	}
	if c, b := get("GET", "/api/zz", ""); c != 404 || b != "none" {
		t.Fatalf("not found: %d %s", c, b)
	}
	if len(s.Reqs()) != 3 || len(*s.Log()) != 3 {
		t.Fatalf("reqs %v", s.Reqs())
	}
	r := s.Last("POST", "/api/b")
	if r.Body != `{"k":1}` || r.Header.Get("X-K") != "v" || s.Last("GET", "").Query != "" {
		t.Fatalf("last: %+v", r)
	}
	if s.Last("GET", "/api/a").Query != "x=1" {
		t.Fatal("query")
	}
}

func TestWsStub(t *testing.T) {
	ws := NewWs(t, func(c *WsConn, msg []byte) { _ = c.Text("echo:" + string(msg)) })
	ws.OnConnect = func(c *WsConn, r *http.Request) { _ = c.Text("hello") }
	dial := func() *websocket.Conn {
		c, _, err := websocket.DefaultDialer.Dial(ws.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := dial()
	defer c.Close()
	if _, m, _ := c.ReadMessage(); string(m) != "hello" {
		t.Fatalf("connect frame %s", m)
	}
	_ = c.WriteMessage(websocket.TextMessage, []byte("sub"))
	if got := ws.Next(t); got != "sub" {
		t.Fatalf("next %s", got)
	}
	if _, m, _ := c.ReadMessage(); string(m) != "echo:sub" {
		t.Fatalf("echo %s", m)
	}
	ws.Send(t, "push")
	if _, m, _ := c.ReadMessage(); string(m) != "push" {
		t.Fatalf("push %s", m)
	}
	ws.Drop(t)
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("expected closed connection")
	}
	c2 := dial()
	defer c2.Close()
	WaitFor(t, func() bool { return ws.Conns() == 2 })
	if len(ws.Msgs()) != 1 {
		t.Fatalf("msgs %v", ws.Msgs())
	}
}

func TestRecvWaitRetry(t *testing.T) {
	ch := make(chan int, 1)
	ch <- 7
	if Recv(t, ch) != 7 {
		t.Fatal("recv")
	}
	var n atomic.Int32
	go func() { time.Sleep(30 * time.Millisecond); n.Store(1) }()
	WaitFor(t, func() bool { return n.Load() == 1 })
	calls := 0
	_, err := RetryOnce(t, func() (int, *errs.Error) {
		calls++
		if calls == 1 {
			return 0, errs.NewMsg(errs.CodeNetFail, "boom")
		}
		return calls, nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("retry: %v %d", err, calls)
	}
}
