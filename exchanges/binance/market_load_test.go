package binance

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// newFapiLoader is a binance linear session whose futures exchangeInfo is body (status 200).
func newFapiLoader(t *testing.T, body func() string) *Binance {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // the response cache lives under the home directory: keep it private to the test
	if dir, err := utils.GetCacheDir(); err == nil {
		_ = os.MkdirAll(dir, 0o755)
	}
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if r.Path == "/fapi/exchangeInfo" {
			return banexgtest.OK(body())
		}
		return banexgtest.Reply{Status: http.StatusNotFound, Body: "{}"}
	})
	e, err := New(map[string]interface{}{
		banexg.OptProxy:       "no",
		banexg.OptCareMarkets: []string{banexg.MarketLinear},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Hosts.Prod[HostFApiPublic] = srv.URL + "/fapi"
	return e
}

func readFapiFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/fapi_exchange_info_2026_12.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The real venue payload carries contract types and statuses the adapter has no special case for
// (TRADIFI_PERPETUAL, PENDING_TRADING): every row must load, none may be dropped.
func TestFapiLoadsEveryContractTypeAndStatus(t *testing.T) {
	e := newFapiLoader(t, func() string { return readFapiFixture(t) })
	mars, err := e.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mars) != 8 {
		t.Fatalf("want 8 markets, got %d", len(mars))
	}
	for _, id := range []string{"BTCUSDT", "OMGUSDT", "GAIBUSDT", "XAUUSDT", "ANTHROPICUSDT", "BTCUSDT_261225", "BTCUSDT_270326", "EURUSDUSDC"} {
		found := false
		for _, m := range mars {
			if m.ID == id {
				found = true
			}
		}
		if !found {
			t.Errorf("%s not loaded", id)
		}
	}
	if m := mars["BTC/USDT:USDT"]; m == nil || !m.Active || !m.Swap {
		t.Errorf("BTCUSDT perpetual: %+v", m)
	}
}

// One row the model cannot decode is skipped; the rest of the list is kept.
func TestFapiBadRowDoesNotDropTheList(t *testing.T) {
	body := strings.Replace(readFapiFixture(t), `"symbol": "BTCUSDT",`, `"symbol": {"x": 1},`, 1)
	e := newFapiLoader(t, func() string { return body })
	mars, err := e.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mars) != 7 {
		t.Fatalf("want the 7 readable markets, got %d", len(mars))
	}
}

// A non-empty payload that yields no market, or a payload without rows, is an error and never an empty catalog.
func TestFapiEmptyOrUnreadablePayloadIsAnError(t *testing.T) {
	for name, body := range map[string]string{
		"empty object": `{}`,
		"empty list":   `{"symbols":[]}`,
		"not json":     `<html>blocked</html>`,
		"all bad rows": `{"symbols":[{"symbol":1},{"symbol":2}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newFapiLoader(t, func() string { return body })
			mars, err := e.LoadMarkets(true, nil)
			if err == nil || len(mars) != 0 {
				t.Fatalf("want an error and no markets, got %d markets, err=%v", len(mars), err)
			}
			if err.Code != errs.CodeInvalidData && err.Code != errs.CodeUnmarshalFail {
				t.Errorf("unexpected code %v", err)
			}
			// a failed load leaves nothing behind: the next load asks the venue again
			if e.GetMarkets() != nil {
				t.Errorf("markets set after a failed load")
			}
		})
	}
}

// A stored response without markets (e.g. a test transport's "{}" cached under a production host) is dropped and
// replaced by a fresh fetch instead of being served for the cache ttl.
func TestFapiPoisonedResponseCacheIsRefetched(t *testing.T) {
	var body = "{}"
	e := newFapiLoader(t, func() string { return body })
	// first run caches the "{}" the stub serves (the shape of the polluted cache)
	e.RequestApiRetry(context.Background(), MethodFapiPublicGetExchangeInfo, map[string]interface{}{}, 0)
	body = readFapiFixture(t)
	mars, err := e.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mars) != 8 {
		t.Fatalf("want 8 markets after the refetch, got %d", len(mars))
	}
	// and the repaired response is what the cache holds now
	mars, err = e.LoadMarkets(true, nil)
	if err != nil || len(mars) != 8 {
		t.Fatalf("second load: %d markets, err=%v", len(mars), err)
	}
}
