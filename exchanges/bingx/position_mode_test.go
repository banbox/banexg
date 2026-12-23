package bingx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestPositionMode(t *testing.T) {
	var mu sync.Mutex
	var method, path string
	var form url.Values
	reply := `{"code":0,"msg":"","data":{"dualSidePosition":"true"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		q, _ := url.ParseQuery(string(b))
		for k, v := range r.URL.Query() {
			q[k] = v
		}
		mu.Lock()
		method, path, form = r.Method, r.URL.Path, q
		out := reply
		mu.Unlock()
		_, _ = w.Write([]byte(out))
	}))
	defer srv.Close()
	e, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "k", banexg.OptApiSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	e.HttpClient = srv.Client()
	e.EnableRateLimit = banexg.BoolFalse
	e.Hosts.Prod[HostRest] = srv.URL
	if caps := banexg.PositionModeCapsOf(e); !caps.Hedge || !caps.SwitchNeedsFlat {
		t.Fatalf("caps: %+v", caps)
	}
	mode, perr := e.FetchPositionMode(nil)
	if perr != nil || mode != banexg.PosModeHedge || method != http.MethodGet || path != "/openApi/swap/v1/positionSide/dual" {
		t.Fatalf("fetch: %q %v %s %s", mode, perr, method, path)
	}
	mu.Lock()
	reply = `{"code":0,"msg":"","data":{"dualSidePosition":"false"}}`
	mu.Unlock()
	if perr = e.SetPositionMode("oneway", nil); perr != nil {
		t.Fatalf("set: %v", perr)
	}
	mu.Lock()
	if method != http.MethodPost || form.Get("dualSidePosition") != "false" {
		t.Fatalf("set request: %s %v", method, form)
	}
	reply = `{"code":104103,"msg":"has open positions"}`
	mu.Unlock()
	if perr = e.SetPositionMode("hedge", nil); perr == nil || perr.Code != errs.CodePositionModeConflict {
		t.Fatalf("want conflict, got %v", perr)
	}
	if perr = e.SetPositionMode("both", nil); perr == nil || perr.Code != errs.CodeParamInvalid {
		t.Fatalf("invalid: %v", perr)
	}
}
