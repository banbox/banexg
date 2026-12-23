package deribit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// The order and trade rows are the response examples of private/get_order_state and get_user_trades_by_order
// (amounts adjusted to two fills). Not verified against a real account.
func TestFetchOrderSumsFillFees(t *testing.T) {
	const order = `{"order_id":"ETH-584830574","order_state":"filled","order_type":"market","instrument_name":"ETH-PERPETUAL","direction":"buy","amount":200,"filled_amount":200,"average_price":203.8,"price":207.3,"creation_timestamp":1590480712800,"last_update_timestamp":1590480712800,"time_in_force":"good_til_cancelled"}`
	const trade = `{"trade_id":"ETH-269606%d","timestamp":1590480712800,"state":"filled","price":203.8,"order_type":"market","order_id":"ETH-584830574","liquidity":"T","instrument_name":"ETH-PERPETUAL","fee_currency":"ETH","fee":0.00036801,"direction":"buy","amount":100}`
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := order
		if strings.HasSuffix(r.URL.Path, "get_user_trades_by_order") {
			queries = append(queries, r.URL.RawQuery)
			result = "[]" // older than 24h: only the historical records have them
			if r.URL.Query().Get("historical") == "true" {
				result = fmt.Sprintf("["+trade+","+trade+"]", 6, 7)
			}
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","result":%s}`, result)
	}))
	defer srv.Close()
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "id", banexg.OptApiSecret: "secret",
		banexg.OptHosts: map[string]interface{}{HostRest: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	od, err := exg.FetchOrder("", "ETH-584830574", nil)
	if err != nil || od.Fee != nil {
		t.Fatalf("plain: %+v %v", od, err)
	}
	od, err = exg.FetchOrder("", "ETH-584830574", map[string]interface{}{banexg.ParamCompleteOrder: true})
	if err != nil {
		t.Fatal(err)
	}
	if od.Fee == nil || od.Fee.Currency != "ETH" || od.Fee.Cost != 0.00073602 || len(od.Trades) != 2 || len(queries) != 2 {
		t.Fatalf("fee: %+v trades %d queries %v", od.Fee, len(od.Trades), queries)
	}
}
