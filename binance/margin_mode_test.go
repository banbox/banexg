package binance

import (
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.MarginModeSetter = (*Binance)(nil)

func TestSetMarginMode(t *testing.T) {
	var mu sync.Mutex
	var form url.Values
	status, body := http.StatusOK, `{"code":200,"msg":"success"}`
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/marginType" && r.URL.Path != "/fapi/v1/marginType" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_ = r.ParseForm()
		mu.Lock()
		form = r.Form
		s, b := status, body
		mu.Unlock()
		w.WriteHeader(s)
		_, _ = w.Write([]byte(b))
	})
	if _, err := e.SetMarginMode("BTC/USDT:USDT", "isolated", nil); err != nil {
		t.Fatalf("SetMarginMode: %v", err)
	}
	mu.Lock()
	if form.Get("marginType") != "ISOLATED" || form.Get("symbol") != "BTCUSDT" {
		t.Fatalf("unexpected form: %v", form)
	}
	status, body = http.StatusBadRequest, `{"code":-4046,"msg":"No need to change margin type."}`
	mu.Unlock()
	if _, err := e.SetMarginMode("BTC/USDT:USDT", "cross", nil); err != nil {
		t.Fatalf("no-change should succeed: %v", err)
	}
	if form.Get("marginType") != "CROSSED" {
		t.Fatalf("unexpected form: %v", form)
	}
	mu.Lock()
	body = `{"code":-4048,"msg":"Margin type cannot be changed if there exists position."}`
	mu.Unlock()
	if _, err := e.SetMarginMode("BTC/USDT:USDT", "cross", nil); err == nil {
		t.Fatal("expected error when position exists")
	}
	if _, err := e.SetMarginMode("BTC/USDT:USDT", "bad", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
}

func TestSetMarginModeRejectsSpot(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) { t.Error("no request expected") })
	e.Markets["BTC/USDT"] = &banexg.Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true}
	if _, err := e.SetMarginMode("BTC/USDT", "cross", map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err == nil || err.Code != errs.CodeApiNotSupport {
		t.Fatalf("expected unsupported, got %v", err)
	}
}
