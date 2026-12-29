package paradex

import (
	"encoding/json"
	"net/url"
	"strconv"
	"testing"

	"github.com/banbox/banexg"
)

// The venue has no candles above one hour: 4h and 1d are built from the hourly ones on UTC boundaries.
func TestFetchOHLCVAggregatesDaily(t *testing.T) {
	const hour, day = int64(3600000), int64(86400000)
	base := int64(1796688000000) // 00:00 UTC
	exg, s := newStub(t)
	s.rsp["GET /v1/markets/klines"] = func() (int, string) {
		s.mu.Lock()
		q, _ := url.ParseQuery(s.reqs[len(s.reqs)-1].Query)
		s.mu.Unlock()
		from, _ := strconv.ParseInt(q.Get("start_at"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("end_at"), 10, 64)
		if q.Get("resolution") != "60" {
			t.Errorf("unexpected resolution %v", q)
		}
		var rows [][]float64
		for ts := (from + hour - 1) / hour * hour; ts <= to; ts += hour {
			i := float64((ts - base) / hour)
			rows = append(rows, []float64{float64(ts), 100 + i, 101 + i, 99 + i, 100.5 + i, 1000})
		}
		body, _ := json.Marshal(map[string]interface{}{"results": rows})
		return 200, string(body)
	}
	const sym = "ETH/USD:USDC"
	// since inside a day starts at the next one; until inside a day still returns that whole day
	bars, err := exg.FetchOHLCV(sym, "1d", base-hour, 5, map[string]interface{}{banexg.ParamUntil: base + day + hour})
	if err != nil || len(bars) != 2 {
		t.Fatalf("1d: %v %d", err, len(bars))
	}
	k := bars[0]
	if k.Time != base || k.Open != 100 || k.High != 124 || k.Low != 99 || k.Close != 123.5 || k.Quote != 24000 || bars[1].Time != base+day {
		t.Fatalf("bar %+v / %+v", k, bars[1])
	}
	bars, err = exg.FetchOHLCV(sym, "4h", base, 3, nil)
	if err != nil || len(bars) != 3 || bars[1].Time != base+4*hour || bars[1].Quote != 4000 {
		t.Fatalf("4h: %v %+v", err, bars)
	}
}
