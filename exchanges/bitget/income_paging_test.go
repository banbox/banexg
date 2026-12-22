package bitget

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Bills come newest first and only page towards older ones: with since the oldest rows of the range are returned,
// ascending.
func TestFetchIncomeHistoryAscendingFromSince(t *testing.T) {
	const total = 150
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		before, _ := strconv.Atoi(r.URL.Query().Get("idLessThan"))
		if before == 0 {
			before = total + 1
		}
		var rows []string
		for id := before - 1; id >= 1 && len(rows) < 100; id-- {
			rows = append(rows, fmt.Sprintf(`{"billId":"%d","symbol":"BTCUSDT","amount":"1","businessType":"close_long","coin":"USDT","cTime":"%d"}`, id, 1700000000000+id))
		}
		fmt.Fprint(w, ok(`{"bills":[`+strings.Join(rows, ",")+`]}`))
	}, MethodMixGetAccountBill)
	seedMarkets(exg)
	res, err := exg.FetchIncomeHistory("", "BTC/USDT:USDT", 1700000000001, 3, nil)
	if err != nil || len(res) != 3 || res[0].TranID != "1" || res[2].TranID != "3" {
		t.Fatalf("since: n=%d err=%v", len(res), err)
	}
	if res, err = exg.FetchIncomeHistory("", "BTC/USDT:USDT", 0, 3, nil); err != nil || len(res) != 3 || res[0].TranID != "148" || res[2].TranID != "150" {
		t.Fatalf("latest: n=%d err=%v", len(res), err)
	}
}
