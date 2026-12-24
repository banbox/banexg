package banexg

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
)

// stubClock is a time endpoint: answer gives the venue time of the n-th read (from 0); gate blocks every read.
type stubClock struct {
	Venue  // nil: only the clock is used
	mu     sync.Mutex
	reads  int
	gate   chan struct{}
	answer func(n int) (int64, *errs.Error)
}

func (s *stubClock) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-params[ParamContext].(context.Context).Done():
			return 0, errs.NewMsg(errs.CodeTimeout, "slow")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return s.answer(s.reads - 1)
}

func ahead(ms int64) func(int) (int64, *errs.Error) {
	return func(int) (int64, *errs.Error) { return time.Now().UnixMilli() + ms, nil }
}

func clockExchange(c *stubClock) *Exchange {
	return &Exchange{ExgInfo: &ExgInfo{Name: "stub"}, Self: c}
}

func near(got, want int64) bool { return got > want-500 && got < want+500 }

func TestClockRejectsUntrustworthyAnswers(t *testing.T) {
	now := func() int64 { return time.Now().UnixMilli() }
	for name, answer := range map[string]func(int) (int64, *errs.Error){
		"error":       func(int) (int64, *errs.Error) { return 0, errs.NewMsg(errs.CodeUnmarshalFail, "garbage") },
		"zero":        func(int) (int64, *errs.Error) { return 0, nil },
		"seconds":     func(int) (int64, *errs.Error) { return now() / 1000, nil },
		"negative":    func(int) (int64, *errs.Error) { return -now(), nil },
		"far past":    ahead(-3 * 86_400_000),
		"future":      ahead(400 * 86_400_000),
		"backwards":   func(n int) (int64, *errs.Error) { return now() - int64(n)*10_000, nil },
		"disagreeing": func(n int) (int64, *errs.Error) { return now() + int64(n)*9_000, nil },
		"unconfirmed large offset": func(n int) (int64, *errs.Error) {
			if n < clockSamples {
				return now() + 600_000, nil
			}
			return now() + 900_000, nil
		},
	} {
		e := clockExchange(&stubClock{answer: answer})
		before := now()
		if got := e.VenueMilliSeconds(); !near(got, before) {
			t.Errorf("%s: an untrusted time was used: %d ms off", name, got-before)
		}
		off, err := e.SyncClock(context.Background())
		if _, ok := e.ClockOffset(); ok || off != 0 || err == nil || err.Code != errs.CodeClockSkew {
			t.Errorf("%s: %d %v %v", name, off, ok, err)
		}
	}
}

func TestClockMedianAndConfirmation(t *testing.T) {
	// one outlier of the three samples does not move the median
	c := &stubClock{answer: func(n int) (int64, *errs.Error) {
		return ahead([]int64{7000, 8500, 7100}[n%3])(n)
	}}
	if off, err := clockExchange(c).SyncClock(context.Background()); err != nil || !near(off, 7100) || c.reads != 3 {
		t.Fatalf("median: %d %v reads %d", off, err, c.reads)
	}
	// a large offset is believed once a second round confirms it
	c = &stubClock{answer: ahead(600_000)}
	if off, err := clockExchange(c).SyncClock(context.Background()); err != nil || !near(off, 600_000) || c.reads != 6 {
		t.Fatalf("large: %d %v reads %d", off, err, c.reads)
	}
}

// remeasure makes the next measurement due and waits for it.
func remeasure(e *Exchange) {
	e.clock.mu.Lock()
	e.clock.next = time.Time{}
	e.clock.mu.Unlock()
	e.syncClock(context.Background(), false, true)
}

func TestClockKeepsLastGoodOffset(t *testing.T) {
	c := &stubClock{answer: ahead(7000)}
	e := clockExchange(c)
	if _, err := e.SyncClock(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.answer = ahead(500 * 86_400_000)
	remeasure(e)
	if off, ok := e.ClockOffset(); !ok || !near(off, 7000) {
		t.Fatalf("after garbage: %d %v", off, ok)
	}
}

func TestClockNeverBlocks(t *testing.T) {
	cancel := &Entry{Method: http.MethodPost, Path: "v5/order/cancel"}
	for name, c := range map[string]struct {
		api    *Entry
		params map[string]interface{}
		want   bool
	}{
		"cancel path":   {cancel, nil, true},
		"delete":        {&Entry{Method: http.MethodDelete, Path: "order"}, nil, true},
		"reduce only":   {&Entry{Method: http.MethodPost, Path: "order"}, map[string]interface{}{ParamReduceOnly: true}, true},
		"new order":     {&Entry{Method: http.MethodPost, Path: "order"}, nil, false},
		"close all":     {&Entry{Method: http.MethodPost, Path: "order"}, map[string]interface{}{ParamClosePosition: true}, true},
		"opening order": {&Entry{Method: http.MethodPost, Path: "order"}, map[string]interface{}{ParamReduceOnly: false}, false},
	} {
		if got := reducesRisk(c.api, c.params); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	quick := func(name string, fn func()) {
		t.Helper()
		start := time.Now()
		fn()
		if d := time.Since(start); d > time.Second {
			t.Fatalf("%s blocked for %v", name, d)
		}
	}
	// a cancel arriving while the very first measurement hangs
	gate := make(chan struct{})
	e := clockExchange(&stubClock{answer: ahead(7000), gate: gate})
	e.syncClock(context.Background(), false, false)
	quick("cancel", func() {
		e.HurryClock()
		e.VenueMilliSeconds()
	})
	close(gate)
	// once an offset is known, a hanging refresh delays nothing and the last good offset is used
	if _, err := e.SyncClock(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.syncClock(context.Background(), false, true)
	hang := make(chan struct{})
	defer close(hang)
	e.Self.(*stubClock).gate = hang
	e.clock.mu.Lock()
	e.clock.next = time.Time{}
	e.clock.mu.Unlock()
	quick("refresh", func() {
		if got := e.VenueMilliSeconds() - time.Now().UnixMilli(); !near(got, 7000) {
			t.Fatalf("offset %d", got)
		}
	})
	// and the first measurement itself is bounded by the caller's deadline
	slow := clockExchange(&stubClock{answer: ahead(7000), gate: hang})
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	quick("deadline", func() {
		if _, err := slow.SyncClock(ctx); err == nil || err.Code != errs.CodeClockSkew {
			t.Fatalf("%v", err)
		}
	})
}
