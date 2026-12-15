package okx

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestPositionMode(t *testing.T) {
	var mu sync.Mutex
	var path, body, reply string
	reply = `{"code":"0","msg":"","data":[{"posMode":"long_short_mode","acctLv":"2"}]}`
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		path, body = r.URL.Path, string(b)
		out := reply
		mu.Unlock()
		_, _ = fmt.Fprint(w, out)
	}, MethodAccountGetConfig, MethodAccountSetPositionMode)
	if caps := banexg.PositionModeCapsOf(exg); !caps.Hedge || !caps.SwitchNeedsFlat || !caps.SwitchNeedsNoOrders {
		t.Fatalf("caps: %+v", caps)
	}
	got, err := exg.FetchPositionMode(nil)
	if err != nil || got != banexg.PosModeHedge {
		t.Fatalf("fetch: %q %v", got, err)
	}
	mu.Lock()
	reply = `{"code":"0","msg":"","data":[{"posMode":"net_mode"}]}`
	mu.Unlock()
	if got, err = exg.FetchPositionMode(nil); err != nil || got != banexg.PosModeOneWay {
		t.Fatalf("fetch net: %q %v", got, err)
	}
	mu.Lock()
	reply = `{"code":"0","msg":"","data":[{"posMode":"long_short_mode"}]}`
	mu.Unlock()
	if err := exg.SetPositionMode("hedge", nil); err != nil {
		t.Fatalf("set: %v", err)
	}
	mu.Lock()
	if path != "/api/v5/account/set-position-mode" || body != `{"posMode":"long_short_mode"}` {
		t.Fatalf("request: %s %s", path, body)
	}
	reply = `{"code":"59000","msg":"Settings failed. Close any open positions or orders before proceeding.","data":[]}`
	mu.Unlock()
	if err := exg.SetPositionMode("oneway", nil); err == nil || err.Code != errs.CodePositionModeConflict {
		t.Fatalf("want PositionModeConflict, got %v", err)
	}
	if err := exg.SetPositionMode("x", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("invalid: %v", err)
	}
}
