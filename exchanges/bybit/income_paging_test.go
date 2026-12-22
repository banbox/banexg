package bybit

import (
	"fmt"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// The transaction log spans at most 7 days per request (one day with startTime alone) and lists newest first:
// with since the windows are walked forward and the oldest rows are returned, ascending.
func TestFetchIncomeHistoryWalksWindows(t *testing.T) {
	const day = int64(24 * 3600 * 1000)
	since := int64(1700000000000)
	rows := []int64{since + day, since + 2*day, since + 10*day, since + 20*day}
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	calls := 0
	setBybitTestRequestWithEndpoint(t, MethodPrivateGetV5AccountTransactionLog, func(params map[string]interface{}) *banexg.HttpRes {
		calls++
		start, end := params["startTime"].(int64), params["endTime"].(int64)
		if end-start >= 7*day {
			t.Fatalf("window too wide: %d", end-start)
		}
		var list []string
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i] >= start && rows[i] <= end {
				list = append(list, fmt.Sprintf(`{"id":"%d","symbol":"BTCUSDT","transactionTime":"%d","type":"TRADE","currency":"USDT","change":"1"}`, i, rows[i]))
			}
		}
		return &banexg.HttpRes{Status: 200, Content: `{"retCode":0,"retMsg":"OK","result":{"list":[` + strings.Join(list, ",") + `],"nextPageCursor":""},"time":1700000000000}`}
	})
	res, err := exg.FetchIncomeHistory("", "", since, 3, map[string]interface{}{banexg.ParamUntil: since + 30*day})
	if err != nil || len(res) != 3 || res[0].Time != rows[0] || res[1].Time != rows[1] || res[2].Time != rows[2] || calls != 2 {
		t.Fatalf("calls=%d n=%d err=%v", calls, len(res), err)
	}
}
