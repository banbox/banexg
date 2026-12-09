package banexg

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

// WsRpc correlates requests with their responses on one long-lived connection: it registers a waiter per request
// id, hands each response frame to the waiter of its id, and fails every waiter when the connection drops.
// Transport, framing, authentication and heartbeat stay with the adapter, which calls Open once the socket is
// connected, Deliver/Route from its read loop and Fail when the socket is lost. The zero value is a closed
// session, ready to use; K is the request id type and R the response (frame) type.
type WsRpc[K comparable, R any] struct {
	// Buf is the frame buffer of a waiter (default 1). Raise it for requests answered by several frames.
	Buf int

	mu   sync.Mutex
	up   bool
	pend map[K]*WsCall[R]
	seq  atomic.Uint64
}

// WsCall is the waiter of one request.
type WsCall[R any] struct {
	c    chan R
	hook func(R)
}

// NextID returns the next request id, starting at 1.
func (s *WsRpc[K, R]) NextID() uint64 { return s.seq.Add(1) }

// Open marks the connection as up: requests can be registered.
func (s *WsRpc[K, R]) Open() {
	s.mu.Lock()
	s.up = true
	s.mu.Unlock()
}

// Fail marks the connection as down and fails every waiter.
func (s *WsRpc[K, R]) Fail() {
	s.mu.Lock()
	s.up = false
	for id, w := range s.pend {
		close(w.c)
		delete(s.pend, id)
	}
	s.mu.Unlock()
}

// Start registers the waiter of id; pair it with Forget (Call does). hook may be nil: when set, Deliver runs it
// before handing the frame over, i.e. in the read loop before any later frame of the connection is processed.
func (s *WsRpc[K, R]) Start(id K, hook func(R)) (*WsCall[R], *errs.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.up {
		return nil, errs.NewMsg(errs.CodeNetFail, "connection is down")
	}
	if s.pend == nil {
		s.pend = make(map[K]*WsCall[R])
	}
	w := &WsCall[R]{c: make(chan R, max(s.Buf, 1)), hook: hook}
	s.pend[id] = w
	return w, nil
}

// Forget removes the waiter of id (no-op when it is already delivered or failed).
func (s *WsRpc[K, R]) Forget(id K) {
	s.mu.Lock()
	delete(s.pend, id)
	s.mu.Unlock()
}

// Recv waits for the next frame of the request: errors on ctx timeout/cancel or when the connection was lost.
func (w *WsCall[R]) Recv(ctx context.Context) (R, *errs.Error) {
	select {
	case r, ok := <-w.c:
		if !ok {
			return r, errs.NewMsg(errs.CodeNetFail, "connection lost")
		}
		return r, nil
	case <-ctx.Done():
		var zero R
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return zero, errs.New(errs.CodeTimeout, ctx.Err())
		}
		return zero, errs.New(errs.CodeCancel, ctx.Err())
	}
}

// Deliver hands the response r to the waiter of id and unregisters it; false when nobody waits for id
// (late response after a timeout, push).
func (s *WsRpc[K, R]) Deliver(id K, r R) bool {
	s.mu.Lock()
	w := s.pend[id]
	delete(s.pend, id)
	s.mu.Unlock()
	if w == nil {
		return false
	}
	if w.hook != nil {
		w.hook(r)
	}
	select {
	case w.c <- r:
		return true
	default:
		return false
	}
}

// Route hands a frame to the waiter of id and keeps it registered, for requests answered by several frames.
// found reports a waiter exists; sent is false when its buffer is full (the frame is dropped).
func (s *WsRpc[K, R]) Route(id K, r R) (found, sent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.pend[id]
	if w == nil {
		return false, false
	}
	select {
	case w.c <- r:
		return true, true
	default:
		return true, false
	}
}

// Call registers id, runs send (which must write the request carrying id) and waits for the response.
// The waiter is always unregistered on return.
func (s *WsRpc[K, R]) Call(ctx context.Context, id K, send func() *errs.Error) (R, *errs.Error) {
	w, err := s.Start(id, nil)
	if err != nil {
		var zero R
		return zero, err
	}
	defer s.Forget(id)
	if err = send(); err != nil {
		var zero R
		return zero, err
	}
	return w.Recv(ctx)
}

// Reconnect redials a connection an adapter manages itself, with exponential backoff (1s doubled up to 30s), until
// connect succeeds (then restore resubscribes) or stopped reports true. what and fields label the failure log.
func Reconnect(what string, stopped func() bool, connect func() *errs.Error, restore func(), fields ...zap.Field) {
	for wait := time.Second; ; wait = min(wait*2, 30*time.Second) {
		time.Sleep(wait)
		if stopped() {
			return
		}
		if err := connect(); err != nil {
			log.Warn(what+" reconnect failed", append(fields, zap.String("err", err.Short()))...)
			continue
		}
		restore()
		return
	}
}
