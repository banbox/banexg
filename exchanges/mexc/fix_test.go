package mexc

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

func TestNoSandbox(t *testing.T) {
	if _, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptEnv: "test"}); err == nil || err.Code != errs.CodeSandboxNotSupport {
		t.Fatalf("env=test must be rejected, not sent to production: %v", err)
	}
}

func TestFutPagingIsBounded(t *testing.T) {
	full := `{"success":true,"code":0,"data":[` + strings.TrimSuffix(strings.Repeat(`{"symbol":"BTC_USDT"},`, pageSize), ",") + `]}`
	exg, reqs := stubServer(t, banexgtest.Routes{
		"GET /api/v1/private/order/list/open_orders":    {200, full},
		"GET /api/v1/private/order/list/order_deals/v3": {200, full},
	})
	if _, err := exg.FetchOpenOrders("BTC/USDT:USDT", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := exg.FetchMyTrades("BTC/USDT:USDT", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(*reqs); n < 2*maxPages || n > 2*maxPages+5 { // plus market loading
		t.Fatalf("requests: %d", n)
	}
}

func TestOrderOptionConflicts(t *testing.T) {
	exg, _ := stubServer(t, nil)
	for _, symbol := range []string{"BTC/USDT", "BTC/USDT:USDT"} {
		for code, params := range map[int]map[string]interface{}{
			errs.CodeParamInvalid: {banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "IOC"},
			errs.CodeNotSupport:   {banexg.ParamTimeInForce: "GTD"},
		} {
			if _, err := exg.CreateOrder(symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 1, params); err == nil || err.Code != code {
				t.Fatalf("%s %v: %v", symbol, params, err)
			}
		}
		if _, err := exg.CreateOrder(symbol, banexg.OdTypeStopMarket, banexg.OdSideBuy, 1, 1, nil); err == nil || err.Code != errs.CodeNotSupport {
			t.Fatalf("stop_market: %v", err)
		}
	}
}
