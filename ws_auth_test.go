package banexg

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
)

// newAuthExg builds a recording exchange whose private clients log in first: the login is {"op":"login"}, the
// answers are the frames "login-ok" and "login-bad", a subscription is {"op":"sub","key":k}.
func newAuthExg(t *testing.T, wait time.Duration) (*Exchange, *[]*recConn, *sync.Mutex) {
	t.Helper()
	exg, dials, mu := newRecExg(t)
	exg.WsSubMsgs = WsEach(func(_ *WsClient, method, key string) (interface{}, *errs.Error) {
		return map[string]string{"op": method, "key": key}, nil
	})
	exg.WsAuth = &WsAuth{
		Wait:  wait,
		Login: func(*WsClient) (interface{}, *errs.Error) { return map[string]string{"op": "login"}, nil },
		Ack: func(_ *WsClient, m *WsMsg) (bool, bool, *errs.Error) {
			switch m.Text {
			case "login-ok":
				return true, true, nil
			case "login-bad":
				return true, false, errs.NewMsg(errs.CodeUnauthorized, "bad key")
			}
			return false, false, nil
		},
	}
	return exg, dials, mu
}

func firstConn(dials *[]*recConn, mu *sync.Mutex) *recConn {
	mu.Lock()
	defer mu.Unlock()
	return (*dials)[0]
}

func TestWsAuthFlushesSubsAfterLogin(t *testing.T) {
	exg, dials, mu := newAuthExg(t, 0)
	client, err := exg.GetClient("rec://a", "spot", "acc")
	if err != nil {
		t.Fatal(err)
	}
	rc := firstConn(dials, mu)
	for _, keys := range [][]string{{"a"}, {"b"}} { // the login is sent once while it is pending
		if err = client.Subscribe(0, keys, false); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "login", func() bool { return rc.count("login") == 1 })
	if rc.count(`"sub"`) != 0 {
		t.Fatalf("subscribed before the login ack: %v", rc.written())
	}
	var wg sync.WaitGroup
	results := make([]*errs.Error, 3)
	for i := range results { // concurrent waiters share the result
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = client.AuthWait(context.Background()) }()
	}
	time.Sleep(20 * time.Millisecond)
	rc.in <- []byte("login-ok")
	wg.Wait()
	for _, r := range results {
		if r != nil {
			t.Fatal(r)
		}
	}
	waitFor(t, "flushed subscriptions", func() bool { return rc.count(`"key":"a"`) == 1 && rc.count(`"key":"b"`) == 1 })
	if err = client.Subscribe(0, []string{"c"}, false); err != nil { // logged in: written directly
		t.Fatal(err)
	}
	waitFor(t, "direct sub", func() bool { return rc.count(`"key":"c"`) == 1 })
	if rc.count("login") != 1 {
		t.Fatalf("login sent again: %v", rc.written())
	}
}

func TestWsAuthFailure(t *testing.T) {
	exg, dials, mu := newAuthExg(t, 0)
	client, err := exg.GetClient("rec://a", "spot", "acc")
	if err != nil {
		t.Fatal(err)
	}
	rc := firstConn(dials, mu)
	if err = client.Subscribe(0, []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "login", func() bool { return rc.count("login") == 1 })
	rc.in <- []byte("login-bad")
	if err = client.AuthWait(context.Background()); err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("AuthWait = %v, want the login failure", err)
	}
	if err = client.Subscribe(0, []string{"b"}, false); err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("Subscribe = %v, want the login failure", err)
	}
	if rc.count(`"sub"`) != 0 || client.HasSubKeyPrefix("b") {
		t.Fatalf("failed subscription left traces: %v", rc.written())
	}
}

func TestWsAuthReconnectLogsInAgain(t *testing.T) {
	exg, dials, mu := newAuthExg(t, 0)
	client, err := exg.GetClient("rec://a", "spot", "acc")
	if err != nil {
		t.Fatal(err)
	}
	rc := firstConn(dials, mu)
	if err = client.Subscribe(0, []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "login", func() bool { return rc.count("login") == 1 })
	rc.in <- []byte("login-ok")
	waitFor(t, "sub", func() bool { return rc.count(`"key":"a"`) == 1 })
	if e := rc.onReConn(); e != nil {
		t.Fatal(e)
	}
	waitFor(t, "second login", func() bool { return rc.count("login") == 2 })
	time.Sleep(20 * time.Millisecond)
	if rc.count(`"key":"a"`) != 1 {
		t.Fatalf("restored before the login ack: %v", rc.written())
	}
	rc.in <- []byte("login-ok")
	waitFor(t, "restored sub", func() bool { return rc.count(`"key":"a"`) == 2 })
}

func TestWsAuthTimeoutResendsLogin(t *testing.T) {
	exg, dials, mu := newAuthExg(t, 30*time.Millisecond)
	client, err := exg.GetClient("rec://a", "spot", "acc")
	if err != nil {
		t.Fatal(err)
	}
	rc := firstConn(dials, mu)
	if err = client.Subscribe(0, []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
	if err = client.AuthWait(context.Background()); err == nil || !strings.Contains(err.Short(), "timeout") {
		t.Fatalf("AuthWait = %v, want timeout", err)
	}
	if err = client.Subscribe(0, []string{"b"}, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second login", func() bool { return rc.count("login") == 2 })
	rc.in <- []byte("login-ok")
	waitFor(t, "flush", func() bool { return rc.count(`"key":"a"`) == 1 && rc.count(`"key":"b"`) == 1 })
}

func TestWsAuthSkipsPublicClients(t *testing.T) {
	exg, dials, mu := newAuthExg(t, 0)
	client, err := exg.GetClient("rec://a", "spot", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Subscribe(0, []string{"a"}, false); err != nil {
		t.Fatal(err)
	}
	rc := firstConn(dials, mu)
	waitFor(t, "sub", func() bool { return rc.count(`"key":"a"`) == 1 })
	if rc.count("login") != 0 {
		t.Fatal("public client logged in")
	}
}
