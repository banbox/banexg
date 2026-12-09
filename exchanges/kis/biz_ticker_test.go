package kis

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// weekdays returns n weekday dates (YYYYMMDD) ending at end, ascending.
func weekdays(end string, n int) []string {
	d := time.UnixMilli(seoulMS(end, "")).In(seoul)
	var res []string
	for len(res) < n {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			res = append(res, d.Format("20060102"))
		}
		d = d.AddDate(0, 0, -1)
	}
	sort.Strings(res)
	return res
}

func dayClose(i int) float64 { return float64(1000 + i) }

// dailyChartHandler serves the daily chart of the dates: newest first, at most 100 rows between the requested dates.
func dailyChartHandler(dates []string, calls *int) handler {
	return func(_ http.ResponseWriter, r *http.Request) (int, string) {
		*calls++
		q := r.URL.Query()
		from, to := q.Get("FID_INPUT_DATE_1"), q.Get("FID_INPUT_DATE_2")
		var rows []map[string]string
		for i := len(dates) - 1; i >= 0 && len(rows) < dayPageMax; i-- {
			if d := dates[i]; d >= from && d <= to {
				c := dayClose(i)
				rows = append(rows, map[string]string{"stck_bsop_date": d, "stck_clpr": fmt.Sprint(c), "stck_oprc": fmt.Sprint(c - 1),
					"stck_hgpr": fmt.Sprint(c + 2), "stck_lwpr": fmt.Sprint(c - 2), "acml_vol": "10", "acml_tr_pbmn": "1000", "adj": q.Get("FID_ORG_ADJ_PRC")})
			}
		}
		out, _ := json.Marshal(map[string]interface{}{"output1": map[string]string{}, "output2": rows, "rt_cd": "0", "msg_cd": "MCA00000", "msg1": "ok"})
		return 200, string(out)
	}
}

const dailyPath = "GET /uapi/domestic-stock/v1/quotations/inquire-daily-itemchartprice"

func TestFetchOHLCVDaily(t *testing.T) {
	dates := weekdays("20261207", 130)
	calls := 0
	s := stubServer(t, map[string]handler{dailyPath: dailyChartHandler(dates, &calls)}, nil)
	ks, err := s.exg.FetchOHLCV("005930.KS", "1d", 0, 120, nil)
	if err != nil || len(ks) != 120 || calls != 2 {
		t.Fatalf("%v %d calls=%d", err, len(ks), calls)
	}
	last := ks[len(ks)-1]
	if last.Time != seoulMS("20261207", "") || last.Close != dayClose(129) || last.Open != dayClose(129)-1 || last.High != dayClose(129)+2 ||
		last.Low != dayClose(129)-2 || last.Volume != 10 || last.Quote != 1000 {
		t.Fatalf("last: %+v", last)
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time <= ks[i-1].Time {
			t.Fatalf("not ascending at %d", i)
		}
	}
	if ks[0].Time != seoulMS(dates[10], "") {
		t.Fatalf("first bar: %v", time.UnixMilli(ks[0].Time).In(seoul))
	}
	if f := s.form("/inquire-daily-itemchartprice"); f["FID_ORG_ADJ_PRC"] != "1" || f["FID_PERIOD_DIV_CODE"] != "D" || f["FID_COND_MRKT_DIV_CODE"] != "J" {
		t.Fatalf("raw prices: %v", f)
	}
	// since reads forward from that day
	calls = 0
	ks, err = s.exg.FetchOHLCV("005930.KS", "1d", seoulMS(dates[120], ""), 0, nil)
	if err != nil || len(ks) != 10 || calls != 1 || ks[0].Time != seoulMS(dates[120], "") {
		t.Fatalf("since: %v %d calls=%d", err, len(ks), calls)
	}
	// since and limit: the first limit bars from since
	ks, err = s.exg.FetchOHLCV("005930.KS", "1d", seoulMS(dates[100], ""), 5, map[string]interface{}{banexg.ParamUntil: seoulMS(dates[125], "")})
	if err != nil || len(ks) != 5 || ks[0].Time != seoulMS(dates[100], "") || ks[4].Time != seoulMS(dates[104], "") {
		t.Fatalf("since+limit: %v %d", err, len(ks))
	}
	if _, err = s.exg.FetchOHLCV("005930.KS", "1d", 0, 3, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre}); err != nil {
		t.Fatal(err)
	}
	if f := s.form("/inquire-daily-itemchartprice"); f["FID_ORG_ADJ_PRC"] != "0" {
		t.Fatalf("adjusted prices: %v", f)
	}
	if _, err = s.exg.FetchOHLCV("005930.KS", "1d", 0, 3, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPost}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("post adjust: %v", err)
	}
	for _, tf := range []string{"2d", "1y", "0m", "x"} {
		if _, err = s.exg.FetchOHLCV("005930.KS", tf, 0, 3, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
			t.Errorf("%s: %v", tf, err)
		}
	}
}

func TestFetchOHLCVWeekMonth(t *testing.T) {
	dates := weekdays("20261207", 130)
	calls := 0
	s := stubServer(t, map[string]handler{dailyPath: dailyChartHandler(dates, &calls)}, nil)
	ks, err := s.exg.FetchOHLCV("005930.KS", "1w", 0, 4, nil)
	if err != nil || len(ks) != 4 {
		t.Fatalf("%v %d", err, len(ks))
	}
	// 2026-12-07 is a Monday: the newest week holds that single day, the one before it five days
	if ks[3].Time != seoulMS("20261207", "") || ks[3].Volume != 10 || ks[2].Time != seoulMS("20261130", "") || ks[2].Volume != 50 {
		t.Fatalf("weeks: %+v %+v", ks[3], ks[2])
	}
	w := ks[2]
	if w.Open != dayClose(124)-1 || w.Close != dayClose(128) || w.High != dayClose(128)+2 || w.Low != dayClose(124)-2 || w.Quote != 5000 {
		t.Fatalf("week bar: %+v", w)
	}
	ks, err = s.exg.FetchOHLCV("005930.KS", "1M", 0, 2, nil)
	if err != nil || len(ks) != 2 || ks[1].Time != seoulMS("20261201", "") || ks[0].Time != seoulMS("20261101", "") {
		t.Fatalf("months: %v %+v", err, ks)
	}
	dec := 0.0
	for _, d := range dates {
		if d >= "20261201" {
			dec += 10
		}
	}
	if ks[1].Volume != dec {
		t.Fatalf("december volume %v want %v", ks[1].Volume, dec)
	}
}

func minuteStamp(i int) string { return fmt.Sprintf("%02d%02d00", 9+i/60, i%60) }

const minutePath = "GET /uapi/domestic-stock/v1/quotations/inquire-time-dailychartprice"

// minuteChartHandler serves 1m bars 09:00-15:30 of the days; the close of minute i of day d is 1000*d+i.
func minuteChartHandler(days []string, calls *int) handler {
	return func(_ http.ResponseWriter, r *http.Request) (int, string) {
		*calls++
		q := r.URL.Query()
		var rows []map[string]string
		for di, day := range days {
			if day != q.Get("FID_INPUT_DATE_1") {
				continue
			}
			for i := 390; i >= 0 && len(rows) < minPageMax; i-- {
				if h := minuteStamp(i); h <= q.Get("FID_INPUT_HOUR_1") {
					c := float64(1000*(di+1) + i)
					rows = append(rows, map[string]string{"stck_bsop_date": day, "stck_cntg_hour": h, "stck_prpr": fmt.Sprint(c),
						"stck_oprc": fmt.Sprint(c - 1), "stck_hgpr": fmt.Sprint(c + 2), "stck_lwpr": fmt.Sprint(c - 2), "cntg_vol": "10", "acml_tr_pbmn": "100"})
				}
			}
		}
		out, _ := json.Marshal(map[string]interface{}{"output1": map[string]string{}, "output2": rows, "rt_cd": "0", "msg_cd": "MCA00000", "msg1": "ok"})
		return 200, string(out)
	}
}

func TestFetchOHLCVMinutes(t *testing.T) {
	days := []string{"20261203", "20261204", "20261207"} // 12-05 and 12-06 are the weekend: empty days
	calls := 0
	s := stubServer(t, map[string]handler{minutePath: minuteChartHandler(days, &calls)}, nil)
	until := map[string]interface{}{banexg.ParamUntil: seoulMS("20261207", "160000")}
	ks, err := s.exg.FetchOHLCV("005930.KS", "5m", 0, 100, until)
	if err != nil || len(ks) != 100 {
		t.Fatalf("%v %d", err, len(ks))
	}
	last := ks[len(ks)-1]
	// the last 5m bar of 12-07 opens at 15:30 and holds the closing auction minute only
	if last.Time != seoulMS("20261207", "153000") || last.Volume != 10 || last.Close != 3000+390 {
		t.Fatalf("last bar: %+v %v", last, time.UnixMilli(last.Time).In(seoul))
	}
	first := ks[0]
	if time.UnixMilli(first.Time).In(seoul).Format("0102 1504") != "1204 1350" {
		t.Fatalf("first bar: %v", time.UnixMilli(first.Time).In(seoul))
	}
	if calls < 4 { // 3 pages for 12-07 (391 rows / 120) and a call for the days below
		t.Fatalf("calls: %d", calls)
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time <= ks[i-1].Time {
			t.Fatalf("not ascending at %d", i)
		}
	}
	// a 5m bar of full data: 09:00-09:04 of 12-04 (second day, base 2000)
	ks, err = s.exg.FetchOHLCV("005930.KS", "5m", seoulMS("20261204", "090000"), 2, until)
	if err != nil || len(ks) != 2 {
		t.Fatalf("since: %v %d", err, len(ks))
	}
	b := ks[0]
	if b.Time != seoulMS("20261204", "090000") || b.Open != 2000-1 || b.Close != 2004 || b.High != 2004+2 || b.Low != 2000-2 || b.Volume != 50 || b.Quote != 500 {
		t.Fatalf("bar: %+v", b)
	}
	// hours: 09:00-10:00 holds 60 minutes
	ks, err = s.exg.FetchOHLCV("005930.KS", "1h", seoulMS("20261204", "090000"), 1, until)
	if err != nil || len(ks) != 1 || ks[0].Volume != 600 || ks[0].Close != 2059 {
		t.Fatalf("1h: %v %+v", err, ks)
	}
	if f := s.form("/inquire-time-dailychartprice"); f["FID_PW_DATA_INCU_YN"] != "N" || f["FID_INPUT_ISCD"] != "005930" {
		t.Fatalf("request: %v", f)
	}
	if _, err = s.exg.FetchOHLCV("005930.KS", "1m", 0, 5, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("adjusted minutes: %v", err)
	}
}

func TestBuckets(t *testing.T) {
	mon := seoulMS("20261207", "")
	if weekStart(seoulMS("20261211", "103000")) != mon || weekStart(mon) != mon || weekStart(seoulMS("20261213", "235959")) != mon {
		t.Fatal("week start")
	}
	if monthStart(seoulMS("20261231", "235959")) != seoulMS("20261201", "") || dayStart(seoulMS("20261207", "153000")) != mon {
		t.Fatal("month/day start")
	}
	b := minuteBucket(10 * 60000)
	if b(seoulMS("20261207", "090959")) != seoulMS("20261207", "090000") || b(seoulMS("20261207", "091000")) != seoulMS("20261207", "091000") ||
		b(seoulMS("20261207", "083000")) != seoulMS("20261207", "083000") || b(seoulMS("20261207", "082959")) != seoulMS("20261207", "082000") {
		t.Fatal("minute bucket")
	}
}
