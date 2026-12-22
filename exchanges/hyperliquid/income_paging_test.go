package hyperliquid

import (
	"fmt"
	"strings"
	"testing"
)

// userFunding returns at most 500 rows from startTime, ascending: the history of a range is read forward and the
// page holds its oldest rows, or without since the newest.
func TestFetchIncomeHistoryPagesForward(t *testing.T) {
	const base, total = int64(1700000000000), 1200
	f := newFake(t)
	f.infoFn = func(req map[string]interface{}) string {
		if req["type"] != "userFunding" {
			return ""
		}
		start := int64(req["startTime"].(float64))
		var rows []string
		for i := 0; i < total && len(rows) < maxFundingPerReq; i++ {
			// two coins settle at the same time
			ts, coin := base+int64(i/2)*3600000, []string{"BTC", "ETH"}[i%2]
			if ts >= start {
				rows = append(rows, fmt.Sprintf(`{"time":%d,"hash":"0x","delta":{"coin":"%s","usdc":"%d","fundingRate":"0"}}`, ts, coin, i))
			}
		}
		return "[" + strings.Join(rows, ",") + "]"
	}
	exg := newTestExg(t, f, nil)
	check := func(since int64, limit, wantLen int, first, last float64) {
		t.Helper()
		res, err := exg.FetchIncomeHistory("FUNDING_FEE", "", since, limit, nil)
		if err != nil || len(res) != wantLen || res[0].Income != first || res[len(res)-1].Income != last {
			t.Fatalf("since %d limit %d: n=%d err=%v", since, limit, len(res), err)
		}
	}
	check(base, 3, 3, 0, 2)
	check(base+3600000, 700, 700, 2, 701)
	check(base, 0, total, 0, total-1)
	check(0, 4, 4, total-4, total-1)
	res, err := exg.FetchIncomeHistory("FUNDING_FEE", "ETH/USDC:USDC", base, 300, nil)
	if err != nil || len(res) != 300 || res[299].Income != 599 {
		t.Fatalf("symbol filter: n=%d err=%v", len(res), err)
	}
}
