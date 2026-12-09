package utils

import (
	"sync"

	"github.com/banbox/banexg/errs"
)

// Cache keeps lazily built values by key: signers per secret, sessions and tokens per account. The zero value is
// ready. The embedded sync.Map (key -> T) gives Store, Delete (drop an expired session) and Range.
type Cache[T any] struct {
	sync.Map
	locks sync.Map
}

// Get returns the value of key while fresh accepts it (nil: forever), else loads it. Loads of one key never run
// concurrently and a failed load is not cached.
func (c *Cache[T]) Get(key string, fresh func(T) bool, load func() (T, *errs.Error)) (T, *errs.Error) {
	cached := func() (T, bool) {
		if v, ok := c.Load(key); ok && (fresh == nil || fresh(v.(T))) {
			return v.(T), true
		}
		var zero T
		return zero, false
	}
	if v, ok := cached(); ok {
		return v, nil
	}
	lock, _ := c.locks.LoadOrStore(key, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	if v, ok := cached(); ok {
		return v, nil
	}
	v, err := load()
	if err == nil {
		c.Store(key, v)
	}
	return v, err
}
