package htx

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// The mark/premium/index kline endpoints take `size` in [1,2000] and no time range, so only the latest 2000 bars
// exist (https://huobiapi.github.io/docs/usdt_swap/v1/en/#get-kline-data-of-mark-price). A backfill that starts
// earlier gets the oldest retained bars, like the other venues with a retention limit, instead of failing.
func TestMarkBackfillBeyondRetention(t *testing.T) {
	const hour = int64(3600_000)
	first := time.Now().UnixMilli()/hour*hour - 1999*hour
	rows := make([]string, 2000)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"id":%d,"open":"1","high":"2","low":"0.5","close":"1.5","vol":"0","amount":"0","count":"0","trade_turnover":"0"}`,
			(first+int64(i)*hour)/1000)
	}
	body := `{"ch":"market.BTC-USDT.mark_price.60min","ts":1,"status":"ok","data":[` + strings.Join(rows, ",") + `]}`
	e, _ := stubServer(t, map[string]string{"GET /index/market/history/linear_swap_mark_price_kline": body})
	get := func(since int64, limit int, params map[string]interface{}) []*banexg.Kline {
		t.Helper()
		params[banexg.ParamPriceType] = banexg.PriceTypeMark
		res, err := e.FetchOHLCV("BTC/USDT:USDT", "1h", since, limit, params)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	since := first - 500*hour
	if res := get(since, 100, map[string]interface{}{}); len(res) != 100 || res[0].Time != first {
		t.Fatalf("from before the retention: %d bars", len(res))
	}
	// a window wholly older than what the venue keeps is empty, not an error
	if res := get(since, 100, map[string]interface{}{banexg.ParamUntil: first - 100*hour}); len(res) != 0 {
		t.Fatalf("older window: %d bars", len(res))
	}
	// a window that straddles the limit gives its retained part
	if res := get(since, 1000, map[string]interface{}{banexg.ParamUntil: first + 3*hour}); len(res) != 3 || res[0].Time != first {
		t.Fatalf("straddling window: %d bars", len(res))
	}
}
