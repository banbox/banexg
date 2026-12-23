package binance

import (
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Option markets are flagged Linear: perpetual-only calls must not reach the USD-M endpoints.
func TestOptionRejectsPerpetualCalls(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %s", r.URL) })
	sym := "DOGE/USDT:USDT-261225-0.038-C"
	e.Markets = banexg.MarketMap{sym: {ID: "DOGE-261225-0.038-C", Symbol: sym, Type: banexg.MarketOption, Linear: true, Option: true, Contract: true}}
	_, err := e.SetLeverage(2, sym, nil)
	if err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("SetLeverage: %v", err)
	}
	if _, err = e.SetMarginMode(sym, banexg.MarginCross, nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("SetMarginMode: %v", err)
	}
	if _, err = e.FetchFundingRate(sym, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("FetchFundingRate: %v", err)
	}
	if _, err = e.FetchFundingRateHistory(sym, 0, 1, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("FetchFundingRateHistory: %v", err)
	}
	if _, err = e.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketOption}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("FetchBalance: %v", err)
	}
}
