package okx

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.MarginModeSetter = (*OKX)(nil)

func TestSetMarginModeIsRememberedForLeverage(t *testing.T) {
	var mu sync.Mutex
	var body string
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 512)
		n, _ := r.Body.Read(buf)
		mu.Lock()
		body = string(buf[:n])
		mu.Unlock()
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"lever":"5","mgnMode":"isolated","instId":"BTC-USDT-SWAP"}]}`)
	}, MethodAccountSetLeverage)
	seedMarket(exg, "BTC-USDT-SWAP", "BTC/USDT:USDT", banexg.MarketLinear)
	m := exg.Markets["BTC/USDT:USDT"]
	m.Contract, m.Swap = true, true

	if got := exg.defaultMarginMode(nil, "BTC/USDT:USDT"); got != banexg.MarginCross {
		t.Fatalf("default should be cross, got %s", got)
	}
	if _, err := exg.SetMarginMode("BTC/USDT:USDT", "isolated", nil); err != nil {
		t.Fatalf("SetMarginMode: %v", err)
	}
	if got := exg.defaultMarginMode(nil, "BTC/USDT:USDT"); got != banexg.MarginIsolated {
		t.Fatalf("mode not remembered: %s", got)
	}
	if _, err := exg.SetLeverage(5, "BTC/USDT:USDT", map[string]interface{}{banexg.ParamNoCache: true}); err != nil {
		t.Fatalf("SetLeverage: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(body, `"mgnMode":"isolated"`) {
		t.Fatalf("leverage request should carry isolated mode: %s", body)
	}
}

func TestSetMarginModeRejectsSpotAndBadMode(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	if _, err := exg.SetMarginMode("BTC/USDT", "cross", nil); err == nil || err.Code != errs.CodeApiNotSupport {
		t.Fatalf("expected unsupported, got %v", err)
	}
	if _, err := exg.SetMarginMode("BTC/USDT", "x", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
}
