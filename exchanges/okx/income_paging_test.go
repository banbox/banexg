package okx

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// Bills come newest first and only page towards older ones: with since the oldest rows of the range are returned,
// ascending, so the caller can continue from the last time.
func TestFetchIncomeHistoryAscendingFromSince(t *testing.T) {
	const total = 250
	exg, server := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		if after == 0 {
			after = total + 1
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		var rows []string
		for id := after - 1; id >= 1 && len(rows) < limit; id-- {
			rows = append(rows, fmt.Sprintf(`{"billId":"%d","ts":"%d","type":"8","balChg":"1","ccy":"USDT"}`, id, 1700000000000+id))
		}
		fmt.Fprintf(w, `{"code":"0","msg":"","data":[%s]}`, strings.Join(rows, ","))
	}, MethodAccountGetBills, MethodAccountGetBillsArchive)
	defer server.Close()
	seedMarket(exg, "BTC-USDT-SWAP", "BTC/USDT:USDT", banexg.MarketLinear) // no market load: the test stays offline
	for _, tc := range []struct {
		since        int64
		limit        int
		n            int
		first, final int64
	}{
		{1700000000001, 3, 3, 1, 3},
		{1700000000001, 0, total, 1, total},
		{0, 3, 3, total - 2, total},
	} {
		res, err := exg.FetchIncomeHistory("", "", tc.since, tc.limit, nil)
		if err != nil || len(res) != tc.n || res[0].Time != 1700000000000+tc.first || res[len(res)-1].Time != 1700000000000+tc.final {
			t.Fatalf("since %d limit %d: n=%d err=%v", tc.since, tc.limit, len(res), err)
		}
	}
}
