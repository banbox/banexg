package okx

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// An order lookup that answers an empty list (or the 51603 code) is CodeOrderNotFound, never CodeDataNotFound.
func TestFetchOrderMissingIsOrderNotFound(t *testing.T) {
	for _, body := range []string{
		`{"code":"0","msg":"","data":[]}`,
		`{"code":"51603","msg":"Order does not exist","data":[]}`,
	} {
		exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprint(w, body)
		}, MethodTradeGetOrder, MethodTradeGetOrderAlgo)
		seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
		for _, algo := range []bool{false, true} {
			_, err := exg.FetchOrder("BTC/USDT", "1", map[string]interface{}{banexg.ParamAlgoOrder: algo})
			if err == nil || err.Code != errs.CodeOrderNotFound {
				t.Fatalf("body %s algo=%v: got %v", body, algo, err)
			}
		}
	}
}
