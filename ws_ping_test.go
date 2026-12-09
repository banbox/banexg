package banexg

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/gorilla/websocket"
)

// recConn is a WsConn that records every written frame and serves frames pushed to in.
type recConn struct {
	*fakeConn
	mu     sync.Mutex
	writes []string
}

func (r *recConn) NextWriter() (io.WriteCloser, error) { return &recBuf{c: r}, nil }

type recBuf struct {
	bytes.Buffer
	c *recConn
}

func (b *recBuf) Close() error {
	b.c.mu.Lock()
	b.c.writes = append(b.c.writes, b.String())
	b.c.mu.Unlock()
	return nil
}

func (r *recConn) written() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.writes...)
}

func (r *recConn) count(sub string) int {
	n := 0
	for _, w := range r.written() {
		if strings.Contains(w, sub) {
			n++
		}
	}
	return n
}

// newRecExg builds an exchange whose connections are recConns (all dials are collected in dials).
func newRecExg(t *testing.T) (*Exchange, *[]*recConn, *sync.Mutex) {
	t.Helper()
	exg := newHookExg(make(chan *WsMsg, 16))
	exg.OnWsReCon = nil
	exg.WsOutChans = map[string]interface{}{}
	exg.WsChanRefs = map[string]map[string]struct{}{}
	exg.wsCheckStop = make(chan struct{})
	var mu sync.Mutex
	var dials []*recConn
	exg.WsDial = func(_ context.Context, _, _, _ string, onReConn func() *errs.Error) (WsConn, error) {
		f := newFakeConn()
		f.onReConn = onReConn
		rc := &recConn{fakeConn: f}
		mu.Lock()
		dials = append(dials, rc)
		mu.Unlock()
		return rc, nil
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg, &dials, &mu
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestWsPingSendsToEveryConnAndStopsOnClose(t *testing.T) {
	exg, dials, mu := newRecExg(t)
	var calls atomic.Int32
	exg.WsPing = &WsPing{Every: 20 * time.Millisecond, Msg: func(c *WsClient) interface{} {
		calls.Add(1)
		if c.MarketType == "skip" {
			return nil
		}
		return []byte("ping")
	}}
	client, err := exg.GetClient("rec://a", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.newConn(true) // a second connection of the same client
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.GetClient("rec://b", "skip", ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ { // more clients and repeated starts must not add runners
		exg.startWsChecker()
	}
	mu.Lock()
	c1, c2, skipped := (*dials)[0], (*dials)[1], (*dials)[2]
	mu.Unlock()
	if second.WsConn != WsConn(c2) {
		t.Fatal("unexpected connection order")
	}
	waitFor(t, "3 pings on each connection", func() bool { return c1.count("ping") >= 3 && c2.count("ping") >= 3 })
	if n := skipped.count("ping"); n != 0 {
		t.Fatalf("client without heartbeat got %d pings", n)
	}
	// one runner: two evaluated clients per tick, so the calls stay within ~2x the ticks of the elapsed time
	if got, ticks := calls.Load(), c1.count("ping"); int(got) > 2*ticks+4 {
		t.Fatalf("Msg called %d times for %d ticks: duplicate runners", got, ticks)
	}
	if err := exg.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond) // let a tick in flight finish
	before := calls.Load()
	time.Sleep(100 * time.Millisecond)
	if after := calls.Load(); after != before {
		t.Fatalf("ping runner still running after Close: %d -> %d", before, after)
	}
}

func TestWsPingMsgKinds(t *testing.T) {
	exg, dials, mu := newRecExg(t)
	exg.WsPing = &WsPing{Every: 10 * time.Millisecond, Msg: func(*WsClient) interface{} { return map[string]string{"op": "ping"} }}
	if _, err := exg.GetClient("rec://a", "spot", ""); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	c := (*dials)[0]
	mu.Unlock()
	waitFor(t, "json ping", func() bool { return c.count(`{"op":"ping"}`) >= 1 })
}

func TestWsPingOnFrameAnswersServerAndHidesFrame(t *testing.T) {
	exg, dials, mu := newRecExg(t)
	got := make(chan *WsMsg, 4)
	exg.OnWsMsg = func(_ *WsClient, m *WsMsg) { got <- m }
	exg.WsPing = &WsPing{OnFrame: func(frame []byte) (interface{}, bool) {
		if string(frame) == "ping" {
			return []byte("pong"), true
		}
		return nil, false
	}}
	client, err := exg.GetClient("rec://a", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := client.newConn(true)
	mu.Lock()
	c1, c2 := (*dials)[0], (*dials)[1]
	mu.Unlock()
	_ = second
	c2.in <- []byte("ping")
	c2.in <- []byte("data")
	waitFor(t, "pong on the connection that was pinged", func() bool { return c2.count("pong") == 1 })
	select {
	case m := <-got:
		if m.Text != "data" {
			t.Fatalf("heartbeat delivered: %q", m.Text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("data frame lost")
	}
	if c1.count("pong") != 0 {
		t.Fatal("pong went to another connection")
	}
}

func TestWsSubscribeRestoreAndUnsubscribe(t *testing.T) {
	exg, dials, mu := newRecExg(t)
	exg.WsSubMsgs = WsEach(func(_ *WsClient, method, key string) (interface{}, *errs.Error) {
		return map[string]string{"m": method, "k": key}, nil
	})
	client, err := exg.GetClient("rec://a", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	c := (*dials)[0]
	mu.Unlock()
	if err := client.Subscribe(0, []string{"t|BTC", "t|ETH"}, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two subscribes", func() bool { return c.count(`"m":"subscribe"`) == 2 })
	if err := client.Subscribe(0, []string{"t|BTC", "t|SOL"}, false); err != nil { // BTC is already subscribed
		t.Fatal(err)
	}
	waitFor(t, "SOL", func() bool { return c.count(`"k":"t|SOL"`) == 1 })
	if n := c.count(`"k":"t|BTC"`); n != 1 {
		t.Fatalf("BTC subscribed %d times", n)
	}
	// reconnect: the default OnWsReCon restores every key of the connection
	if rerr := c.onReConn(); rerr != nil {
		t.Fatal(rerr)
	}
	waitFor(t, "restore", func() bool { return c.count(`"m":"subscribe"`) == 3+3 })
	if err := exg.Unwatch(client, "out", []string{"t|ETH", "t|none"}, []string{"ETH"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "unsubscribe", func() bool { return c.count(`"m":"unsubscribe"`) == 1 })
	if keys := client.GetSubKeys(1); len(keys) != 2 {
		t.Fatalf("keys after unsubscribe: %v", keys)
	}
	if err := client.Subscribe(0, []string{"t|ETH"}, false); err != nil { // an unsubscribed key can be subscribed again
		t.Fatal(err)
	}
	waitFor(t, "ETH again", func() bool { return c.count(`"k":"t|ETH"`) == 4 })
}

func TestWsWatchSharesChannelAndCountsRefs(t *testing.T) {
	exg, dials, mu := newRecExg(t)
	exg.WsSubMsgs = WsEach(func(_ *WsClient, method, key string) (interface{}, *errs.Error) { return key, nil })
	client, err := exg.GetClient("rec://a", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := Watch[int](exg, client, "ch", "", []string{"k1"}, []string{"A"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Watch[int](exg, client, "ch", "", []string{"k2"}, []string{"B"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("output channel is not shared")
	}
	mu.Lock()
	c := (*dials)[0]
	mu.Unlock()
	waitFor(t, "both keys written", func() bool { return len(c.written()) == 2 })
	if err := exg.Unwatch(client, "ch", []string{"k1"}, []string{"A"}); err != nil {
		t.Fatal(err)
	}
	if keys := client.GetSubKeys(1); len(keys) != 1 || keys[0] != "k2" {
		t.Fatalf("keys = %v", keys)
	}
}

func TestWsSubscribeFailureLeavesNoRecordedKeys(t *testing.T) {
	exg, dials, mu := newRecExg(t)
	fail := true
	exg.WsSubMsgs = WsEach(func(_ *WsClient, _, key string) (interface{}, *errs.Error) {
		if fail {
			return nil, errs.NewMsg(errs.CodeRunTime, "no token")
		}
		return key, nil
	})
	client, err := exg.GetClient("rec://a", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Subscribe(0, []string{"k"}, false); err == nil {
		t.Fatal("want error")
	}
	if client.HasSubKeyPrefix("k") {
		t.Fatal("failed subscribe left the key recorded, a retry would be skipped")
	}
	fail = false
	if err := client.Subscribe(0, []string{"k"}, false); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	c := (*dials)[0]
	mu.Unlock()
	waitFor(t, "retry written", func() bool { return len(c.written()) == 1 })
}

// A gzip frame is inflated by the transport before WsPing.OnFrame sees it: adapters need no inflate of their own.
func TestWsPingOnFrameSeesInflatedFrames(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`{"ping":1700000000}`))
	_ = zw.Close()
	frame := buf.Bytes()
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.WriteMessage(websocket.BinaryMessage, frame)
		_, _, _ = conn.ReadMessage() // the pong reply
	}))
	defer server.Close()
	seen := make(chan string, 1)
	exg := newHookExg(make(chan *WsMsg, 4))
	exg.wsCheckStop = make(chan struct{})
	exg.WsPing = &WsPing{OnFrame: func(frame []byte) (interface{}, bool) {
		seen <- string(frame)
		return nil, true
	}}
	t.Cleanup(func() { _ = exg.Close() })
	if _, err := exg.GetClient("ws"+strings.TrimPrefix(server.URL, "http"), "spot", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-seen:
		if got != `{"ping":1700000000}` {
			t.Fatalf("OnFrame got %q, want the inflated text", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no frame")
	}
}
