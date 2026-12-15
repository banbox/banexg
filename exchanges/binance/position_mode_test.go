package binance

import (
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestPositionModeCapsDeclared(t *testing.T) {
	e := completeOrderExchange(t, func(http.ResponseWriter, *http.Request) {})
	caps := banexg.PositionModeCapsOf(e)
	if !caps.Hedge || !caps.SwitchNeedsFlat || !caps.SwitchNeedsNoOrders {
		t.Fatalf("caps: %+v", caps)
	}
}

func TestFetchPositionMode(t *testing.T) {
	for _, dual := range []string{"true", "false"} {
		e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/positionSide/dual" && r.URL.Path != "/fapi/v1/positionSide/dual" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"dualSidePosition":` + dual + `}`))
		})
		got, err := e.FetchPositionMode(nil)
		want := banexg.PosModeOneWay
		if dual == "true" {
			want = banexg.PosModeHedge
		}
		if err != nil || got != want {
			t.Fatalf("dual=%s: %q %v", dual, got, err)
		}
	}
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	if _, err := e.FetchPositionMode(nil); err == nil {
		t.Fatal("a reply without dualSidePosition must be an error, not a guessed mode")
	}
}

func TestSetPositionMode(t *testing.T) {
	var mu sync.Mutex
	var form url.Values
	var method string
	status, body := http.StatusOK, `{"code":200,"msg":"success"}`
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		form, method = r.Form, r.Method
		s, b := status, body
		mu.Unlock()
		w.WriteHeader(s)
		_, _ = w.Write([]byte(b))
	})
	if err := e.SetPositionMode("hedge", nil); err != nil {
		t.Fatalf("SetPositionMode: %v", err)
	}
	mu.Lock()
	if method != http.MethodPost || form.Get("dualSidePosition") != "true" {
		t.Fatalf("request: %s %v", method, form)
	}
	status, body = http.StatusBadRequest, `{"code":-4059,"msg":"No need to change position side."}`
	mu.Unlock()
	if err := e.SetPositionMode("oneway", nil); err != nil {
		t.Fatalf("no-change should succeed: %v", err)
	}
	if form.Get("dualSidePosition") != "false" {
		t.Fatalf("form: %v", form)
	}
	for name, msg := range map[string]string{
		"positions":   `{"code":-4068,"msg":"Position side cannot be changed if there exists position."}`,
		"open orders": `{"code":-4067,"msg":"Position side cannot be changed if there exists open orders."}`,
	} {
		mu.Lock()
		body = msg
		mu.Unlock()
		if err := e.SetPositionMode("hedge", nil); err == nil || err.Code != errs.CodePositionModeConflict {
			t.Fatalf("%s: want PositionModeConflict, got %v", name, err)
		}
	}
	if err := e.SetPositionMode("both", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("invalid mode: %v", err)
	}
}
