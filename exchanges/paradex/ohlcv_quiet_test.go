package paradex

import (
	"encoding/json"
	"net/url"
	"strconv"
	"testing"

	"github.com/banbox/banexg"
)

// A sparse market trades in few minutes: closed quiet ones are flat bars at the previous close, also when the whole
// window is quiet; nothing is invented before the first trade or for the running minute.
func TestFetchOHLCVFillsQuietBuckets(t *testing.T) {
	const minute = int64(60000)
	base := int64(1796702400000)
	trades := map[int64]float64{base + minute: 100, base + 5*minute: 110}
	exg, s := newStub(t)
	s.rsp["GET /v1/markets/klines"] = func() (int, string) {
		s.mu.Lock()
		q, _ := url.ParseQuery(s.reqs[len(s.reqs)-1].Query)
		s.mu.Unlock()
		from, _ := strconv.ParseInt(q.Get("start_at"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("end_at"), 10, 64)
		var rows [][]float64
		for ts, px := range trades {
			if ts >= from && ts <= to {
				rows = append(rows, []float64{float64(ts), px, px, px, px, 50})
			}
		}
		body, _ := json.Marshal(map[string]interface{}{"results": rows})
		return 200, string(body)
	}
	const sym = "ETH/USD:USDC"
	bars, err := exg.FetchOHLCV(sym, "1m", base, 8, nil)
	if err != nil || len(bars) != 7 {
		t.Fatalf("since before the first trade: %v %d", err, len(bars))
	}
	for i, want := range []float64{100, 100, 100, 100, 110, 110, 110} {
		if bars[i].Time != base+int64(i+1)*minute || bars[i].Close != want {
			t.Fatalf("bar %d: %+v", i, bars[i])
		}
	}
	bars, err = exg.FetchOHLCV(sym, "1m", base+10*minute, 3, nil)
	if err != nil || len(bars) != 3 || bars[0].Close != 110 || bars[0].Volume != 0 {
		t.Fatalf("quiet window: %v %+v", err, bars)
	}
	now := exg.MilliSeconds()
	now -= now % minute
	trades = map[int64]float64{now - 3*minute: 120}
	bars, err = exg.FetchOHLCV(sym, "1m", now-3*minute, 0, map[string]interface{}{banexg.ParamUntil: now + minute})
	if err != nil || len(bars) == 0 || bars[len(bars)-1].Time >= now {
		t.Fatalf("running minute: %v %+v", err, bars)
	}
}
