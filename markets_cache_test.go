package banexg

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
)

type fakeVenue struct {
	*Exchange
	calls [][]string
	mu    sync.Mutex
	n     atomic.Int32
}

// newFakeVenue builds an exchange whose catalog holds one market per type: "<type>-<name>".
func newFakeVenue(t *testing.T, name string, opts map[string]interface{}, testNet bool, marketsKey string) *fakeVenue {
	t.Helper()
	v := &fakeVenue{}
	v.Exchange = &Exchange{
		ExgInfo: &ExgInfo{ID: "fake", Name: name},
		Options: opts,
		Hosts: &ExgHosts{
			Prod: map[string]string{"rest": "https://prod"},
			Test: map[string]string{"rest": "https://test"},
		},
		MarketsKey: marketsKey,
	}
	v.Options[OptEnv] = map[bool]string{true: "test", false: ""}[testNet]
	if err := v.Init(); err != nil {
		t.Fatal(err)
	}
	v.MarketsKey = marketsKey
	v.FetchMarkets = func(types []string, params map[string]interface{}) (MarketMap, *errs.Error) {
		v.mu.Lock()
		v.calls = append(v.calls, append([]string(nil), types...))
		v.mu.Unlock()
		v.n.Add(1)
		res := MarketMap{}
		for _, ty := range types {
			sym := ty + "-" + name + "-" + marketsKey
			res[sym] = &Market{ID: sym, Symbol: sym, Type: ty, Base: "B", Quote: "Q", Precision: &Precision{}}
		}
		return res, nil
	}
	return v
}

func resetMarketsCache() {
	marketsLock.Lock()
	marketsCache = map[string]*marketsEntry{}
	marketsLock.Unlock()
}

func symbolsOf(m MarketMap) string {
	var res []string
	for k := range m {
		res = append(res, k)
	}
	return strings.Join(sortedStrs(res), ",")
}

func sortedStrs(a []string) []string {
	for i := range a {
		for j := i + 1; j < len(a); j++ {
			if a[j] < a[i] {
				a[i], a[j] = a[j], a[i]
			}
		}
	}
	return a
}

func TestMarketsCacheSharedAndIsolated(t *testing.T) {
	resetMarketsCache()
	opt := func(cares ...string) map[string]interface{} {
		return map[string]interface{}{OptCareMarkets: cares}
	}
	a := newFakeVenue(t, "FakeA", opt(MarketSpot), false, "")
	if _, err := a.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	// same catalog, second instance: served from cache (this was the inverted-expiry bug)
	a2 := newFakeVenue(t, "FakeA", opt(MarketSpot), false, "")
	if mars, err := a2.LoadMarkets(false, nil); err != nil || a2.n.Load() != 0 || len(mars) != 1 {
		t.Fatalf("expect cache hit: err=%v calls=%d mars=%v", err, a2.n.Load(), mars)
	}
	// testnet, other marketsKey and other fees are different catalogs
	for i, o := range []*fakeVenue{
		newFakeVenue(t, "FakeA", opt(MarketSpot), true, ""),
		newFakeVenue(t, "FakeA", opt(MarketSpot), false, "acc2"),
		newFakeVenue(t, "FakeA", map[string]interface{}{OptCareMarkets: []string{MarketSpot}, OptFees: map[string]map[string]float64{"linear": {"taker": 0.1}}}, false, ""),
	} {
		if _, err := o.LoadMarkets(false, nil); err != nil || o.n.Load() != 1 {
			t.Fatalf("case %d: expect own fetch: err=%v calls=%d", i, err, o.n.Load())
		}
	}
	// other venue name never collides
	b := newFakeVenue(t, "FakeB", opt(MarketSpot), false, "")
	if _, err := b.LoadMarkets(false, nil); err != nil || b.n.Load() != 1 {
		t.Fatalf("FakeB calls=%d err=%v", b.n.Load(), err)
	}
}

func TestMarketsCachePerType(t *testing.T) {
	resetMarketsCache()
	spot := newFakeVenue(t, "FakeT", map[string]interface{}{OptCareMarkets: []string{MarketSpot}}, false, "")
	linear := newFakeVenue(t, "FakeT", map[string]interface{}{OptCareMarkets: []string{MarketLinear}}, false, "")
	both := newFakeVenue(t, "FakeT", map[string]interface{}{OptCareMarkets: []string{MarketSpot, MarketLinear}}, false, "")
	if mars, err := spot.LoadMarkets(false, nil); err != nil || symbolsOf(mars) != "spot-FakeT-" {
		t.Fatalf("spot: %v %v", err, symbolsOf(mars))
	}
	// linear must not see spot (no union), and only fetches its own type
	mars, err := linear.LoadMarkets(false, nil)
	if err != nil || symbolsOf(mars) != "linear-FakeT-" {
		t.Fatalf("linear: %v %v", err, symbolsOf(mars))
	}
	if len(linear.calls) != 1 || len(linear.calls[0]) != 1 || linear.calls[0][0] != MarketLinear {
		t.Fatalf("linear fetched %v", linear.calls)
	}
	// spot instance loaded again still has only spot
	if mars, _ = spot.LoadMarkets(true, nil); symbolsOf(mars) != "spot-FakeT-" {
		t.Fatalf("spot after linear: %v", symbolsOf(mars))
	}
	// an instance caring both is served wholly from cache
	if mars, err = both.LoadMarkets(false, nil); err != nil || len(mars) != 2 || both.n.Load() != 0 {
		t.Fatalf("both: %v %v calls=%d", err, symbolsOf(mars), both.n.Load())
	}
}

func TestMarketsCacheSymbolScopedBypass(t *testing.T) {
	resetMarketsCache()
	opts := func() map[string]interface{} { return map[string]interface{}{OptCareMarkets: []string{MarketSpot}} }
	scoped := newFakeVenue(t, "FakeS", opts(), false, "")
	if _, err := scoped.LoadMarkets(false, map[string]interface{}{ParamSymbols: []string{"X"}}); err != nil {
		t.Fatal(err)
	}
	withOpt := opts()
	withOpt[OptSymbols] = []string{"Y"}
	scoped2 := newFakeVenue(t, "FakeS", withOpt, false, "")
	if _, err := scoped2.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	marketsLock.RLock()
	n := len(marketsCache)
	marketsLock.RUnlock()
	if n != 0 {
		t.Fatalf("symbol scoped loads wrote %d cache entries", n)
	}
	// and they do not read it either
	full := newFakeVenue(t, "FakeS", opts(), false, "")
	if _, err := full.LoadMarkets(false, nil); err != nil || full.n.Load() != 1 {
		t.Fatal(err)
	}
	scoped3 := newFakeVenue(t, "FakeS", opts(), false, "")
	if _, err := scoped3.LoadMarkets(false, map[string]interface{}{ParamSymbols: []string{"X"}}); err != nil || scoped3.n.Load() != 1 {
		t.Fatalf("scoped load must fetch, calls=%d", scoped3.n.Load())
	}
}

func TestMarketsCacheExpireAndReload(t *testing.T) {
	resetMarketsCache()
	opts := func() map[string]interface{} { return map[string]interface{}{OptCareMarkets: []string{MarketSpot}} }
	a := newFakeVenue(t, "FakeE", opts(), false, "")
	if _, err := a.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	// reload refetches even when fresh
	if _, err := a.LoadMarkets(true, nil); err != nil || a.n.Load() != 2 {
		t.Fatalf("reload calls=%d err=%v", a.n.Load(), err)
	}
	// expired entries are refetched by the next instance
	marketsLock.Lock()
	for _, ent := range marketsCache {
		ent.ts -= int64(exgMarketExpireMins+1) * 60000
	}
	marketsLock.Unlock()
	b := newFakeVenue(t, "FakeE", opts(), false, "")
	if _, err := b.LoadMarkets(false, nil); err != nil || b.n.Load() != 1 {
		t.Fatalf("expired calls=%d err=%v", b.n.Load(), err)
	}
}

func TestMarketsCacheNoCareMarkets(t *testing.T) {
	resetMarketsCache()
	a := newFakeVenue(t, "FakeN", map[string]interface{}{}, false, "")
	a.FetchMarkets = func(types []string, params map[string]interface{}) (MarketMap, *errs.Error) {
		return MarketMap{"a": {Symbol: "a", Type: "spot", Precision: &Precision{}}, "b": {Symbol: "b", Type: "linear", Precision: &Precision{}}}, nil
	}
	mars, err := a.LoadMarkets(false, nil)
	if err != nil || len(mars) != 2 {
		t.Fatalf("no cares keeps everything: %v %v", err, mars)
	}
}

func TestMarketsCacheConcurrent(t *testing.T) {
	resetMarketsCache()
	var wg sync.WaitGroup
	var fetches atomic.Int32
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ty := []string{MarketSpot, MarketLinear}[i%2]
			v := newFakeVenue(t, "FakeC", map[string]interface{}{OptCareMarkets: []string{ty}}, false, "")
			inner := v.FetchMarkets
			v.FetchMarkets = func(types []string, params map[string]interface{}) (MarketMap, *errs.Error) {
				fetches.Add(1)
				time.Sleep(5 * time.Millisecond)
				return inner(types, params)
			}
			mars, err := v.LoadMarkets(false, nil)
			if err != nil || len(mars) != 1 {
				t.Errorf("%s: %v %v", ty, err, mars)
			}
		}(i)
	}
	wg.Wait()
	if fetches.Load() > 2 {
		t.Fatalf("each type should be fetched once, got %d fetches", fetches.Load())
	}
}

// One instance loaded from many goroutines fetches once and every caller gets the catalog.
func TestLoadMarketsSameInstanceConcurrent(t *testing.T) {
	resetMarketsCache()
	v := newFakeVenue(t, "FakeS", map[string]interface{}{OptCareMarkets: []string{MarketSpot}}, false, "")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if mars, err := v.LoadMarkets(false, nil); err != nil || len(mars) != 1 {
				t.Errorf("load: %v %v", err, mars)
			}
		}()
	}
	wg.Wait()
	if v.n.Load() != 1 {
		t.Fatalf("want 1 fetch, got %d", v.n.Load())
	}
}

// An empty fetch result is not kept in the process cache: the next load asks the venue again.
func TestEmptyFetchIsNotCached(t *testing.T) {
	resetMarketsCache()
	v := newFakeVenue(t, "emptycache", map[string]interface{}{OptCareMarkets: []string{"spot"}}, false, "k")
	empty := true
	inner := v.FetchMarkets
	v.FetchMarkets = func(types []string, params map[string]interface{}) (MarketMap, *errs.Error) {
		if empty {
			v.n.Add(1)
			return MarketMap{}, nil
		}
		return inner(types, params)
	}
	if m, err := v.LoadMarkets(true, nil); err != nil || len(m) != 0 {
		t.Fatalf("first load: %d markets, err=%v", len(m), err)
	}
	empty = false
	v2 := newFakeVenue(t, "emptycache", map[string]interface{}{OptCareMarkets: []string{"spot"}}, false, "k") // same catalog key
	m, err := v2.LoadMarkets(false, nil)
	if err != nil || len(m) != 1 {
		t.Fatalf("second load must refetch: %d markets, err=%v", len(m), err)
	}
}
