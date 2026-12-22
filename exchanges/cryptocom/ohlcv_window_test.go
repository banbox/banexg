package cryptocom

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The venue returns the newest `count` rows of the window, so a forward page without end_ts
// would skip everything between since and the last page.
func TestFetchOHLCVForwardStartsAtSince(t *testing.T) {
	const hour = int64(3600000)
	now := int64(1_700_000_000_000) / hour * hour
	gapFrom, gapTo := now-700*hour, now-690*hour
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "public/get-instruments") {
			_, _ = w.Write(readFile(t, "instruments.json"))
			return
		}
		q := r.URL.Query()
		start, _ := strconv.ParseInt(q.Get("start_ts"), 10, 64)
		end, _ := strconv.ParseInt(q.Get("end_ts"), 10, 64)
		count, _ := strconv.Atoi(q.Get("count"))
		if end == 0 {
			end = now
		}
		var rows []map[string]interface{}
		for ts := end - hour; ts >= start && len(rows) < count; ts -= hour {
			if ts >= gapFrom && ts < gapTo {
				continue
			}
			rows = append(rows, map[string]interface{}{"t": ts, "o": "1", "h": "1", "l": "1", "c": "1", "v": "1"})
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "result": map[string]interface{}{"data": rows}})
	}))
	defer srv.Close()
	exg := newExgFor(t, &fakeServer{Server: srv})
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	since := now - 1000*hour
	bars, err := exg.FetchOHLCV("BTC/USDT", "1h", since, 500, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 500 || bars[0].Time != since {
		t.Fatalf("n=%d first=%d want %d", len(bars), bars[0].Time, since)
	}
	for i := 1; i < len(bars); i++ {
		if step := bars[i].Time - bars[i-1].Time; step != hour && bars[i].Time != gapTo {
			t.Fatalf("skipped bars at %d: step %d", bars[i].Time, step)
		}
	}
}
