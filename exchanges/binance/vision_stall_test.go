package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func setVisionTimeouts(t *testing.T, total, stall time.Duration) {
	oldTotal, oldStall, oldDelay := binanceVisionRequestTimeout, binanceVisionStallTimeout, binanceVisionRetryDelay
	binanceVisionRequestTimeout, binanceVisionStallTimeout, binanceVisionRetryDelay = total, stall, time.Millisecond
	t.Cleanup(func() {
		binanceVisionRequestTimeout, binanceVisionStallTimeout, binanceVisionRetryDelay = oldTotal, oldStall, oldDelay
	})
}

// visionRoute serves the two production archive hosts from local test servers,
// so that the alternation between them is exercised.
type visionRoute map[string]*url.URL

func (r visionRoute) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	target := r[req.URL.Host]
	clone.URL.Scheme, clone.URL.Host, clone.Host = target.Scheme, target.Host, target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func newVisionRouted(t *testing.T, primary, secondary http.HandlerFunc) *Binance {
	route := visionRoute{}
	for base, handler := range map[string]http.HandlerFunc{
		binanceVisionBaseURL: primary, binanceVisionS3BaseURL: secondary,
	} {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		from, _ := url.Parse(base)
		route[from.Host], _ = url.Parse(server.URL)
	}
	return &Binance{Exchange: &banexg.Exchange{ExgInfo: &banexg.ExgInfo{ID: "binance"}, HttpClient: &http.Client{Transport: route}}}
}

// stallBody sends the headers and part of the body, then nothing.
func stallBody(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Length", "100")
	_, _ = w.Write([]byte("part"))
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func TestVisionStalledBodyRetriesAlternateURL(t *testing.T) {
	setVisionTimeouts(t, time.Minute, 100*time.Millisecond)
	var first, second atomic.Int32
	exchange := newVisionRouted(t, func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		stallBody(w, r)
	}, func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		_, _ = w.Write([]byte("data"))
	})
	start := time.Now()
	body, found, err := exchange.fetchVisionRelPath(context.Background(), "x.zip")
	if err != nil || !found || string(body) != "data" || first.Load() != 1 || second.Load() != 1 {
		t.Fatalf("body %q, found %v, attempts %d/%d, err %v", body, found, first.Load(), second.Load(), err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("stall detected too late: %v", elapsed)
	}
}

func TestVisionSlowSteadyBodyIsNotAborted(t *testing.T) {
	setVisionTimeouts(t, time.Minute, 500*time.Millisecond)
	const chunks = 12 // 12 x 100ms is well beyond the stall timeout
	var requests atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Length", strconv.Itoa(chunks))
		for i := 0; i < chunks; i++ {
			time.Sleep(100 * time.Millisecond)
			_, _ = w.Write([]byte("a"))
			w.(http.Flusher).Flush()
		}
	}
	exchange := newVisionRouted(t, handler, handler)
	body, found, err := exchange.fetchVisionRelPath(context.Background(), "x.zip")
	if err != nil || !found || len(body) != chunks || requests.Load() != 1 {
		t.Fatalf("len %d, found %v, requests %d, err %v", len(body), found, requests.Load(), err)
	}
}

func TestVisionCallerCancelReturnsPromptly(t *testing.T) {
	setVisionTimeouts(t, time.Minute, time.Minute)
	exchange := newVisionRouted(t, stallBody, stallBody)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, _, err := exchange.fetchVisionRelPath(ctx, "x.zip")
	if err == nil || err.Code != errs.CodeTimeout || time.Since(start) > 5*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestVisionAllAttemptsStallReturnTimeout(t *testing.T) {
	// one variant stalls before the headers, the other in the middle of the body
	noHeader := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	for name, stall := range map[string]http.HandlerFunc{"header": noHeader, "body": stallBody} {
		t.Run(name, func(t *testing.T) {
			setVisionTimeouts(t, time.Minute, 50*time.Millisecond)
			var requests atomic.Int32
			handler := func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				stall(w, r)
			}
			exchange := newVisionRouted(t, handler, handler)
			start := time.Now()
			_, found, err := exchange.fetchVisionRelPath(context.Background(), "x.zip")
			if found || err == nil || err.Code != errs.CodeTimeout {
				t.Fatalf("found %v, err %v; want timeout", found, err)
			}
			if requests.Load() != maxVisionDownloadAttempts || time.Since(start) > 10*time.Second {
				t.Fatalf("requests %d after %v", requests.Load(), time.Since(start))
			}
		})
	}
}
