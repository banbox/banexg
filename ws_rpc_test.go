package banexg

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
)

func newRpc() *WsRpc[uint64, string] {
	s := &WsRpc[uint64, string]{}
	s.Open()
	return s
}

func rpcLen(s *WsRpc[uint64, string]) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pend)
}

func rpcCode(t *testing.T, err *errs.Error, want int) {
	t.Helper()
	if err == nil || err.Code != want {
		t.Fatalf("want code %d, got %v", want, err)
	}
}

func TestWsRpcCall(t *testing.T) {
	s := newRpc()
	id := s.NextID()
	rsp, err := s.Call(context.Background(), id, func() *errs.Error {
		go s.Deliver(id, "ok")
		return nil
	})
	if err != nil || rsp != "ok" {
		t.Fatalf("got %q %v", rsp, err)
	}
	if rpcLen(s) != 0 {
		t.Fatal("waiter leaked")
	}
	if s.Deliver(id, "late") {
		t.Fatal("deliver to a finished request")
	}
}

func TestWsRpcClosedAndSendFail(t *testing.T) {
	s := &WsRpc[uint64, string]{}
	_, err := s.Call(context.Background(), 1, func() *errs.Error { t.Fatal("sent while down"); return nil })
	rpcCode(t, err, errs.CodeNetFail)
	s.Open()
	_, err = s.Call(context.Background(), 1, func() *errs.Error { return errs.NewMsg(errs.CodeIOWriteFail, "boom") })
	rpcCode(t, err, errs.CodeIOWriteFail)
	if rpcLen(s) != 0 {
		t.Fatal("waiter leaked after send failure")
	}
}

func TestWsRpcTimeoutAndCancel(t *testing.T) {
	s := newRpc()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := s.Call(ctx, 1, func() *errs.Error { return nil })
	rpcCode(t, err, errs.CodeTimeout)
	if rpcLen(s) != 0 {
		t.Fatal("waiter leaked after timeout")
	}
	if s.Deliver(1, "late") {
		t.Fatal("late response must be ignored")
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	_, err = s.Call(ctx2, 2, func() *errs.Error { cancel2(); return nil })
	rpcCode(t, err, errs.CodeCancel)
	if rpcLen(s) != 0 {
		t.Fatal("waiter leaked after cancel")
	}
}

func TestWsRpcFailAll(t *testing.T) {
	s := newRpc()
	const n = 50
	var wg sync.WaitGroup
	errc := make(chan *errs.Error, n)
	started := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		id := s.NextID()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Call(context.Background(), id, func() *errs.Error { started <- struct{}{}; return nil })
			errc <- err
		}()
	}
	for i := 0; i < n; i++ {
		<-started
	}
	s.Fail()
	wg.Wait()
	close(errc)
	for err := range errc {
		rpcCode(t, err, errs.CodeNetFail)
	}
	if rpcLen(s) != 0 {
		t.Fatal("waiters left after Fail")
	}
	_, err := s.Start(1, nil)
	rpcCode(t, err, errs.CodeNetFail)
	s.Open() // reconnect
	if _, err = s.Start(1, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWsRpcOutOfOrderConcurrent(t *testing.T) {
	s := newRpc()
	const n = 200
	reqs := make(chan uint64, n)
	// the "server" answers in reverse arrival order after all requests arrived
	go func() {
		ids := make([]uint64, 0, n)
		for id := range reqs {
			ids = append(ids, id)
			if len(ids) == n {
				for i := n - 1; i >= 0; i-- {
					s.Deliver(ids[i], "r")
				}
			}
		}
	}()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		id := s.NextID()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rsp, err := s.Call(ctx, id, func() *errs.Error { reqs <- id; return nil })
			if err != nil || rsp != "r" {
				t.Errorf("id %d: %q %v", id, rsp, err)
			}
		}()
	}
	wg.Wait()
	close(reqs)
	if rpcLen(s) != 0 {
		t.Fatal("waiters left")
	}
}

func TestWsRpcRouteAndHook(t *testing.T) {
	s := &WsRpc[string, int]{Buf: 2}
	s.Open()
	var hooked int
	w, _ := s.Start("a", func(r int) { hooked = r })
	if found, sent := s.Route("a", 1); !found || !sent {
		t.Fatal("route 1")
	}
	s.Route("a", 2)
	if found, sent := s.Route("a", 3); !found || sent {
		t.Fatal("full buffer must drop the frame")
	}
	if found, _ := s.Route("zzz", 1); found {
		t.Fatal("unknown id")
	}
	for want := 1; want <= 2; want++ {
		if got, err := w.Recv(context.Background()); err != nil || got != want {
			t.Fatalf("recv %d: %d %v", want, got, err)
		}
	}
	if !s.Deliver("a", 9) || hooked != 9 {
		t.Fatal("hook not run by Deliver")
	}
	w2, _ := s.Start("b", nil)
	s.Fail()
	if _, err := w2.Recv(context.Background()); err == nil || err.Code != errs.CodeNetFail {
		t.Fatal("Fail must fail the waiter")
	}
}

func BenchmarkWsRpcCall(b *testing.B) {
	s := &WsRpc[uint64, int]{}
	s.Open()
	ctx := context.Background()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			id := s.NextID()
			_, _ = s.Call(ctx, id, func() *errs.Error { s.Deliver(id, 1); return nil })
		}
	})
}
