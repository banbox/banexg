package banexg

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/gorilla/websocket"
)

// fakeConn is an in-memory read-only WsConn fed through a channel.
type fakeConn struct {
	id       int
	in       chan []byte
	onReConn func() *errs.Error
	closed   atomic.Bool
	down     atomic.Bool // simulates a conn that is not usable but still open
	once     sync.Once
}

func newFakeConn() *fakeConn { return &fakeConn{in: make(chan []byte, 8)} }

func (f *fakeConn) Close() error {
	f.closed.Store(true)
	f.once.Do(func() { close(f.in) })
	return nil
}
func (f *fakeConn) WriteClose() error                   { return f.Close() }
func (f *fakeConn) ReConnect() error                    { return nil }
func (f *fakeConn) NextWriter() (io.WriteCloser, error) { return nil, errors.New("read only") }
func (f *fakeConn) IsOK() bool                          { return !f.closed.Load() && !f.down.Load() }
func (f *fakeConn) GetID() int                          { return f.id }
func (f *fakeConn) SetID(id int)                        { f.id = id }
func (f *fakeConn) ReadMsg() ([]byte, error) {
	msg, ok := <-f.in
	if !ok {
		return nil, errors.New("closed")
	}
	return msg, nil
}

func newHookExg(got chan *WsMsg) *Exchange {
	return &Exchange{
		ExgInfo:   &ExgInfo{},
		WsHub:     WsHub{WSClients: map[string]*WsClient{}},
		OnWsMsg:   func(_ *WsClient, msg *WsMsg) { got <- msg },
		OnWsReCon: func(*WsClient, int) *errs.Error { return nil },
	}
}

func TestWsDialHookAndDecodeHook(t *testing.T) {
	got := make(chan *WsMsg, 4)
	exg := newHookExg(got)
	var fakes []*fakeConn
	var dialArgs []string
	exg.WsDial = func(_ context.Context, url, mt, acc string, onReConn func() *errs.Error) (WsConn, error) {
		f := newFakeConn()
		f.onReConn = onReConn
		fakes = append(fakes, f)
		dialArgs = append(dialArgs, url+"|"+mt+"|"+acc)
		return f, nil
	}
	exg.WsDecode = func(_ *WsClient, raw []byte) (*WsMsg, *errs.Error) {
		if raw[0] == 0x00 { // binary frame handled entirely by the hook
			return nil, nil
		}
		return &WsMsg{Event: "decoded", Text: string(raw)}, nil
	}
	client, err := exg.GetClient("custom://stream", "spot", "acc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	if len(fakes) != 1 || dialArgs[0] != "custom://stream|spot|acc" || fakes[0].id != 1 {
		t.Fatalf("dial = %v fakes=%d", dialArgs, len(fakes))
	}
	fakes[0].in <- []byte{0x00, 0x01}
	fakes[0].in <- []byte("plain")
	select {
	case msg := <-got:
		if msg.Event != "decoded" || msg.Text != "plain" {
			t.Fatalf("msg = %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no message")
	}
	if fakes[0].onReConn == nil {
		t.Fatal("onReConn not passed")
	}
}

func TestWsDecodeReplayBinaryRoundTrip(t *testing.T) {
	raw := []byte{0xff, 0xfe, 0x00, 0x80}
	text := wsDumpText(raw)
	if !strings.HasPrefix(text, wsB64Prefix) {
		t.Fatalf("binary not encoded: %q", text)
	}
	if back := wsUndumpText([]byte(text)); string(back) != string(raw) {
		t.Fatalf("round trip = %v", back)
	}
	if wsDumpText([]byte(`{"a":1}`)) != `{"a":1}` {
		t.Fatal("text frame must stay as is")
	}
	// replay through HandleRawMsg hands the original bytes to the decoder
	var seen []byte
	c := &WsClient{Exg: &Exchange{WsDecode: func(_ *WsClient, b []byte) (*WsMsg, *errs.Error) {
		seen = b
		return nil, nil
	}}}
	c.HandleRawMsg([]byte(text))
	if string(seen) != string(raw) {
		t.Fatalf("decoder saw %v", seen)
	}
}

func TestWsRefreshURLOnReconnect(t *testing.T) {
	var queries []string
	var mu sync.Mutex
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		n := len(queries)
		mu.Unlock()
		_ = conn.WriteMessage(websocket.TextMessage, []byte{byte('0' + n)})
		_ = conn.UnderlyingConn().Close()
	}))
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	var calls atomic.Int32
	args := map[string]interface{}{OptWsURL: func() (string, error) {
		return base + "?token=t" + string(rune('0'+calls.Add(1))), nil
	}}
	conn, err := newWebSocket(1, base, base, args, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.WsConn.(*WebSocket).waitReconnect = func(time.Duration) bool { return true }
	t.Cleanup(func() { _ = conn.Close() })
	for i := 0; i < 2; i++ {
		if _, rerr := conn.ReadMsg(); rerr != nil {
			t.Fatal(rerr)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(queries) < 2 || queries[0] != "token=t1" || queries[1] != "token=t2" {
		t.Fatalf("queries = %v", queries)
	}
}

func TestWsRefreshURLKeepsClientKey(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r, nil); err == nil {
			defer conn.Close()
			_, _, _ = conn.ReadMessage()
		}
	}))
	defer server.Close()
	exg := newHookExg(make(chan *WsMsg, 1))
	var asked string
	exg.WsRefreshURL = func(url, mt, acc string) (string, error) {
		asked = url
		return url + "?token=fresh", nil
	}
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	client, err := exg.GetClient(base, "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	if asked != base || client.URL != base {
		t.Fatalf("asked=%q client.URL=%q", asked, client.URL)
	}
	if got, ok := exg.FindWSClient("@" + base); !ok || got != client {
		t.Fatal("client not found by original key")
	}
}

func TestWsMaxConnsLimitsNewConns(t *testing.T) {
	for _, tc := range []struct{ max, want int }{{1, 1}, {0, 2}} {
		exg := newHookExg(make(chan *WsMsg, 1))
		exg.WsMaxConns = tc.max
		exg.WsDial = func(_ context.Context, _, _, _ string, _ func() *errs.Error) (WsConn, error) {
			f := newFakeConn()
			f.down.Store(true)
			return f, nil
		}
		client, err := exg.GetClient("custom://x", "spot", "")
		if err != nil {
			t.Fatal(err)
		}
		client.AddSubs(0, []string{"k"})
		conns, lock := client.LockConns()
		n := len(conns)
		lock.Unlock()
		client.Close()
		if n != tc.want {
			t.Fatalf("WsMaxConns=%d: conns=%d want %d", tc.max, n, tc.want)
		}
	}
}

func TestAddSubsHardCapAndDropSubs(t *testing.T) {
	exg := newHookExg(make(chan *WsMsg, 4))
	exg.WsMaxConns = 2
	exg.WsMaxSubs = func(mt string) int {
		if mt == "spot" {
			return 3
		}
		return 0
	}
	exg.WsDial = func(context.Context, string, string, string, func() *errs.Error) (WsConn, error) {
		return newFakeConn(), nil
	}
	client, err := exg.GetClient("custom://cap", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	add := func(keys ...string) (*AsyncConn, *errs.Error) { return client.AddSubs(0, keys) }
	c1, err := add("a", "b", "c")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := add("d") // the first connection is full: a second one opens
	if err != nil || c2.GetID() == c1.GetID() {
		t.Fatalf("want a new connection, got %v %v", c2, err)
	}
	if _, err = add("e", "f", "g"); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("no room must be an error: %v", err)
	}
	if _, err = add("w", "x", "y", "z"); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("more keys than one connection takes: %v", err)
	}
	if c, err := add("d", "e", "f"); err != nil || c.GetID() != c2.GetID() { // d is already counted
		t.Fatalf("got %v %v", c, err)
	}
	dropped := client.DropSubs([]string{"a", "e", "unknown"})
	if len(dropped) != 2 || len(dropped[c1.GetID()]) != 1 || dropped[c1.GetID()][0] != "a" ||
		len(dropped[c2.GetID()]) != 1 || dropped[c2.GetID()][0] != "e" {
		t.Fatalf("dropped by connection: %v", dropped)
	}
	if c, err := add("g"); err != nil || c.GetID() != c1.GetID() && c.GetID() != c2.GetID() {
		t.Fatalf("freed room must be reused: %v %v", c, err)
	}
	// without a hook there is no cap
	exg.WsMaxSubs = nil
	if _, err = add("1", "2", "3", "4", "5"); err != nil {
		t.Fatal(err)
	}
}

func TestReplayHandleDefaultsToRawFrames(t *testing.T) {
	got := make(chan *WsMsg, 4)
	exg := newHookExg(got)
	exg.WsDial = func(context.Context, string, string, string, func() *errs.Error) (WsConn, error) {
		return newFakeConn(), nil
	}
	if exg.ReplayHandle("OrderBooks") != nil {
		t.Fatal("only raw frames have a built-in handler")
	}
	handle := exg.ReplayHandle("wsMsg")
	if err := handle(&WsLog{Content: `["custom://replay","spot","acc","{\"e\":\"x\"}"]`}); err != nil {
		t.Fatal(err)
	}
	if msg := <-got; !strings.Contains(msg.Text, `"e":"x"`) {
		t.Fatalf("frame not dispatched: %+v", msg)
	}
	if err := handle(&WsLog{Content: `["only","three","items"]`}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("short entry: %v", err)
	}
	custom := func(*WsLog) *errs.Error { return nil }
	exg.WsReplayFn = map[string]func(*WsLog) *errs.Error{"wsMsg": custom}
	if reflect.ValueOf(exg.ReplayHandle("wsMsg")).Pointer() != reflect.ValueOf(custom).Pointer() {
		t.Fatal("an adapter handler must win over the built-in one")
	}
	for _, c := range exg.WSClientSnapshot() {
		c.Close()
	}
}

// readLimitServer counts the connections it accepts; each one gets a frame every beat (never when beat is 0).
func readLimitServer(t *testing.T, beat time.Duration) (string, *atomic.Int32) {
	t.Helper()
	var conns atomic.Int32
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conns.Add(1)
		go func() { // drain: lets the library answer control frames
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()
		for beat > 0 {
			time.Sleep(beat)
			if conn.WriteMessage(websocket.TextMessage, []byte("x")) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/ws", &conns
}

func TestWsReadLimitRedialsSilentConnection(t *testing.T) {
	url, conns := readLimitServer(t, 0)
	exg := newHookExg(make(chan *WsMsg, 64))
	exg.WsReadLimit = 100 * time.Millisecond
	exg.wsCheckStop = make(chan struct{})
	t.Cleanup(func() { _ = exg.Close() })
	client, err := exg.GetClient(url, "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, conn := range client.conns {
		conn.WsConn.(*WebSocket).waitReconnect = func(time.Duration) bool { return true }
	}
	waitFor(t, "a redial of the silent connection", func() bool { return conns.Load() >= 2 })
}

func TestWsReadLimitKeepsLiveConnection(t *testing.T) {
	url, conns := readLimitServer(t, 20*time.Millisecond)
	got := make(chan *WsMsg, 256)
	exg := newHookExg(got)
	exg.WsReadLimit = 150 * time.Millisecond
	exg.wsCheckStop = make(chan struct{})
	t.Cleanup(func() { _ = exg.Close() })
	if _, err := exg.GetClient(url, "spot", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if n := conns.Load(); n != 1 || len(got) < 10 {
		t.Fatalf("connections %d, frames %d: a live connection must not be redialed", n, len(got))
	}
}

func TestGorillaLazyDialOnConnectAndPermanentFailure(t *testing.T) {
	url, conns := readLimitServer(t, 20*time.Millisecond)
	exg := &Exchange{ExgInfo: &ExgInfo{ID: "t"}, HttpClient: &http.Client{}}
	var connected atomic.Int32
	var failures atomic.Value
	reject := false
	dial := exg.GorillaDial(GorillaOpts{
		ReadLimit: time.Second, Lazy: true,
		Handshake: func(u, _ string) (string, http.Header, error) {
			if reject {
				return "", nil, errs.NewMsg(errs.CodeUnauthorized, "no grant")
			}
			return u, nil, nil
		},
		Permanent: func(err error, _ int) bool { return err.(*errs.Error).Code == errs.CodeUnauthorized },
		OnFail:    func(_, acc string, err error) { failures.Store(acc + ":" + err.Error()) },
		OnConnect: func(_, _ string, write func([]byte) error) {
			connected.Add(1)
			if err := write([]byte("hello")); err != nil {
				t.Errorf("write in OnConnect: %v", err)
			}
		},
	})
	conn, err := dial(context.Background(), url, "spot", "acc", func() *errs.Error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if conns.Load() != 0 || connected.Load() != 0 {
		t.Fatal("a lazy conn dialed before the first read")
	}
	if data, rerr := conn.ReadMsg(); rerr != nil || string(data) != "x" || connected.Load() != 1 || conns.Load() != 1 {
		t.Fatalf("first read %q %v, connected %d", data, rerr, connected.Load())
	}
	reject = true
	_ = conn.ReConnect()
	if _, rerr := conn.ReadMsg(); rerr == nil || conn.IsOK() {
		t.Fatalf("a permanent failure must end the stream: %v ok=%v", rerr, conn.IsOK())
	}
	if got, _ := failures.Load().(string); !strings.HasPrefix(got, "acc:") {
		t.Fatalf("OnFail not called: %q", got)
	}
}
