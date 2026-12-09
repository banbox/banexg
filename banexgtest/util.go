package banexgtest

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/errs"
)

const waitTimeout = 5 * time.Second

// Fixture reads testdata/<name> of the package under test.
func Fixture(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Recv waits for one value on ch (default 5s, or the given timeout) and fails the test when none arrives.
func Recv[T any](t testing.TB, ch <-chan T, timeout ...time.Duration) T {
	t.Helper()
	d := waitTimeout
	if len(timeout) > 0 {
		d = timeout[0]
	}
	select {
	case v := <-ch:
		return v
	case <-time.After(d):
		t.Fatalf("timeout after %v waiting for a %T", d, *new(T))
	}
	panic("unreachable")
}

// WaitFor polls cond every 10ms until it holds, failing the test after 5s.
func WaitFor(t testing.TB, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(waitTimeout); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("condition not met in time")
}

// LiveOnly skips the test unless BANEXG_LIVE=1 and every env var in need (credentials) is set.
func LiveOnly(t testing.TB, need ...string) {
	t.Helper()
	if os.Getenv("BANEXG_LIVE") != "1" {
		t.Skip("set BANEXG_LIVE=1 to run live tests")
	}
	for _, k := range need {
		if os.Getenv(k) == "" {
			t.Skipf("live test needs %s", k)
		}
	}
}

// RetryOnce runs fn and, after a transient network failure, once more after 2s.
func RetryOnce[T any](t testing.TB, fn func() (T, *errs.Error)) (T, *errs.Error) {
	t.Helper()
	res, err := fn()
	if err != nil && (err.Code == errs.CodeNetFail || err.Code == errs.CodeConnectFail || err.Code == errs.CodeTimeout) {
		t.Logf("transient failure, retrying once: %v", err.Short())
		time.Sleep(2 * time.Second)
		return fn()
	}
	return res, err
}
