package banexg

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/banbox/banexg/errs"
)

// 429/418 and risky 5xx never reach the adapter hook; other failures go to it first, then to mapHTTPError.
func TestMapHTTPFailure(t *testing.T) {
	hook := func(_ *Entry, _ int, _ string) *errs.Error { return errs.NewMsg(errs.CodeOrderRejected, "biz") }
	e := &Exchange{MapApiError: hook}
	risky := &Entry{Risky: true}
	cases := []struct {
		name   string
		api    *Entry
		status int
		want   int
	}{
		{"429", nil, http.StatusTooManyRequests, errs.CodeRateLimit},
		{"418", nil, http.StatusTeapot, errs.CodeTemporarilyBanned},
		{"503 risky", risky, http.StatusServiceUnavailable, errs.CodeExecutionUnknown},
		{"503 plain", &Entry{}, http.StatusServiceUnavailable, errs.CodeOrderRejected},
		{"400", risky, http.StatusBadRequest, errs.CodeOrderRejected},
	}
	for _, c := range cases {
		err := e.mapHTTPFailure(c.api, c.status, "")
		if c.want == errs.CodeOrderRejected && (err == nil || err.Code != c.want) {
			t.Fatalf("%s: got %v want hook error", c.name, err)
		}
		if c.want != errs.CodeOrderRejected && err != nil {
			t.Fatalf("%s: adapter hook must be skipped, got %v", c.name, err)
		}
		if err == nil {
			if got := mapHTTPError(c.api, c.status); got.Code != c.want {
				t.Fatalf("%s: default code %d want %d", c.name, got.Code, c.want)
			}
		}
	}
	e.MapRiskyError = hook
	if err := e.mapHTTPFailure(risky, http.StatusInternalServerError, ""); err == nil || err.Code != errs.CodeOrderRejected {
		t.Fatalf("MapRiskyError must decide risky 5xx, got %v", err)
	}
}

func TestMarketLimitsZeroValue(t *testing.T) {
	var m Market
	if m.Limits.Amount.Min != 0 || m.Limits.ToString() != "" {
		t.Fatalf("zero limits must be unset: %q", m.Limits.ToString())
	}
	m.Limits.Leverage.Max = 20
	raw, _ := json.Marshal(&m)
	var back Market
	if err := json.Unmarshal(raw, &back); err != nil || back.Limits != m.Limits || back.Limits.ToString() != "l:[0-20]" {
		t.Fatalf("limits round trip failed: %v %+v", err, back.Limits)
	}
}

func TestMarketOfSymbolOf(t *testing.T) {
	spot := &Market{ID: "BTC_USDT", Symbol: "BTC/USDT", Type: MarketSpot}
	lin := &Market{ID: "BTC_USDT", Symbol: "BTC/USDT:USDT", Type: MarketLinear}
	e := &Exchange{ExgInfo: &ExgInfo{}}
	e.MarketsById = MarketArrMap{"BTC_USDT": {spot, lin}}
	if e.SymbolByID("BTC_USDT", MarketLinear) != lin.Symbol || e.SymbolByID("BTC_USDT", "") != spot.Symbol {
		t.Fatal("typed lookup must match the market type, untyped takes the first")
	}
	if e.SymbolByID("NOPE", "") != "NOPE" || e.MarketByID("NOPE", MarketSpot) != nil {
		t.Fatal("unknown ids fall back to the id / nil")
	}
}

func TestNewOrderBook(t *testing.T) {
	asks := [][2]float64{{101, 1}, {102, 2}}
	bids := [][2]float64{{100, 3}}
	b := NewOrderBook("BTC/USDT", 5, 7, asks, bids, 0, 10)
	if b.Symbol != "BTC/USDT" || b.TimeStamp != 5 || b.Nonce != 7 || b.Limit != 10 || b.Asks.Depth != 2 || b.Bids.Depth != 1 {
		t.Fatalf("unexpected book %+v", b)
	}
	if p, _ := b.Asks.Level(0); p != 101 {
		t.Fatalf("best ask %v", p)
	}
	if b = NewOrderBook("X", 0, 0, asks, bids, 5, 5); b.Asks.Depth != 5 || b.Bids.Depth != 5 {
		t.Fatalf("depth is a floor: %d %d", b.Asks.Depth, b.Bids.Depth)
	}
}

func TestRateLimitWaitHook(t *testing.T) {
	e := &Exchange{RateLimitWait: func(h http.Header) (int64, bool) { return 21, true }}
	if secs, ok := e.rateLimitWait(http.Header{}); !ok || secs != 21 {
		t.Fatalf("hook ignored: %d %v", secs, ok)
	}
	if _, ok := e.rateLimitWait(http.Header{"Retry-After": {"5"}}); ok {
		t.Fatal("Retry-After must win over the hook")
	}
}
