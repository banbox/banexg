package utils

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestCacheGet(t *testing.T) {
	var c Cache[int]
	var loads atomic.Int32
	load := func() (int, *errs.Error) { return int(loads.Add(1)), nil }
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Get("k", nil, load)
		}()
	}
	wg.Wait()
	if v, _ := c.Get("k", nil, load); v != 1 {
		t.Fatalf("one load per key, got %d", v)
	}
	if v, _ := c.Get("k", func(v int) bool { return v > 1 }, load); v != 2 {
		t.Fatalf("stale value must reload, got %d", v)
	}
	c.Delete("k")
	fail := func() (int, *errs.Error) { return 0, errs.NewMsg(errs.CodeNetFail, "x") }
	if _, err := c.Get("k", nil, fail); err == nil {
		t.Fatal("load error")
	}
	if v, _ := c.Get("k", nil, load); v != 3 {
		t.Fatalf("failures are not cached, got %d", v)
	}
}

func TestCursorPages(t *testing.T) {
	var sizes []int
	var cursors []interface{}
	base := map[string]interface{}{"s": "x"}
	next := []string{"a", "b", "b"}
	err := CursorPages(base, "limit", 10, 100, func(req map[string]interface{}) (int, string, *errs.Error) {
		sizes = append(sizes, req["limit"].(int))
		cursors = append(cursors, req["cursor"])
		return 10, next[len(sizes)-1], nil
	})
	if err != nil || len(sizes) != 3 || sizes[0] != 10 || cursors[0] != nil || cursors[2] != "b" || len(base) != 1 {
		t.Fatalf("%v %v %v %v", err, sizes, cursors, base)
	}
	sizes = nil
	_ = CursorPages(nil, "limit", 10, 15, func(req map[string]interface{}) (int, string, *errs.Error) {
		sizes = append(sizes, req["limit"].(int))
		return req["limit"].(int), "n" + string(rune('0'+len(sizes))), nil
	})
	if len(sizes) != 2 || sizes[1] != 5 {
		t.Fatalf("limit: %v", sizes)
	}
}
