package tushare

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const indexBasic = `{"code":0,"msg":null,"data":{"fields":["ts_code","name","market","publisher","list_date","exp_date"],"items":[
["399300.SZ","沪深300","SZSE","中证公司","20050408",null],["000300.SH","沪深300","SSE","中证公司","20050408",null],
["000905.SH","中证500","SSE","中证公司","20070115",null]]}}`

func day(s string) int64 { return parseCn(dayLayout, s) }

func table(fields string, rows ...string) string {
	return fmt.Sprintf(`{"code":0,"msg":null,"data":{"fields":["%s"],"items":[%s]}}`,
		strings.ReplaceAll(fields, ",", `","`), strings.Join(rows, ","))
}

// serveWith points a loaded adapter at a server whose answer depends on the request and records the requests.
func serveWith(t *testing.T, exg *Tushare, answer func(recorded) string) *[]recorded {
	t.Helper()
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			APIName string                 `json:"api_name"`
			Params  map[string]interface{} `json:"params"`
			Fields  string                 `json:"fields"`
		}
		_ = json.Unmarshal(body, &req)
		rec := recorded{API: req.APIName, Params: req.Params, Fields: req.Fields}
		reqs = append(reqs, rec) // the adapter calls sequentially
		_, _ = w.Write([]byte(answer(rec)))
	}))
	t.Cleanup(srv.Close)
	exg.Hosts.Prod[HostMain] = srv.URL
	return &reqs
}

func setCap(t *testing.T, method string, size int) {
	old, had := pageCaps[method]
	pageCaps[method] = size
	t.Cleanup(func() {
		if had {
			pageCaps[method] = old
		} else {
			delete(pageCaps, method)
		}
	})
}

func wantCode(t *testing.T, what string, err *errs.Error, code int) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Fatalf("%s: got %v, want code %d", what, err, code)
	}
}

func groupIDs(items []*banexg.GroupInfo) []string {
	res := make([]string, len(items))
	for i, g := range items {
		res[i] = g.Group
	}
	return res
}

func memberStr(m *banexg.GroupMember) string {
	end := ""
	if m.End > 0 {
		end = cnTime(m.End, dayLayout)
	}
	return m.Symbol + " " + cnTime(m.Start, dayLayout) + "-" + end
}

func memberStrs(items []*banexg.GroupMember) []string {
	res := make([]string, len(items))
	for i, m := range items {
		res[i] = memberStr(m)
	}
	return res
}

func TestFetchGroups(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{MethodIndexBasic: indexBasic})
	var _ banexg.ConstituentFetcher = exg
	if d := banexg.Describe(exg); !slices.Contains(d.Capabilities, "ConstituentFetcher") || len(d.Params["FetchGroups"]) != 2 {
		t.Fatalf("describe %v %v", d.Capabilities, d.Params)
	}
	gs, err := exg.FetchGroups(banexg.GroupIndex, nil)
	if err != nil || !slices.Equal(groupIDs(gs), []string{"index:000300.SH", "index:000905.SH", "index:399300.SZ"}) || gs[1].Name != "中证500" {
		t.Fatalf("index groups %v %v", err, groupIDs(gs))
	}

	gs, err = exg.FetchGroups(banexg.GroupSector, nil)
	if err != nil || !slices.Equal(groupIDs(gs), []string{"sector:SW2021:801010.SI", "sector:SW2021:801016.SI",
		"sector:SW2021:801780.SI", "sector:SW2021:850111.SI"}) {
		t.Fatalf("sector groups %v %v", err, groupIDs(gs))
	}
	if r := last(reqs); r.API != MethodIndexClass || r.Params["src"] != "SW2021" || r.Params["level"] != nil || r.Fields != classifyFields {
		t.Fatalf("classify request %+v", r)
	}
	if g := gs[0]; g.Name != "农林牧渔" || g.Level != 1 || g.Parent != "" {
		t.Fatalf("L1 %+v", g)
	}
	if g := gs[1]; g.Level != 2 || g.Parent != "sector:SW2021:801010.SI" {
		t.Fatalf("L2 %+v", g)
	}
	if g := gs[3]; g.Name != "种子" || g.Level != 3 || g.Parent != "sector:SW2021:801016.SI" || g.Info.Get("industry_code") != "110101" {
		t.Fatalf("L3 %+v", g)
	}
	// the classification is fetched once per scheme; level filters it locally
	n := len(*reqs)
	gs[0].Name = "changed by the caller"
	gs, err = exg.FetchGroups(banexg.GroupSector, map[string]interface{}{paramLevel: "L1"})
	if err != nil || len(gs) != 2 || gs[0].Name != "农林牧渔" || gs[1].Group != "sector:SW2021:801780.SI" || len(*reqs) != n {
		t.Fatalf("L1 filter %v %v, %d requests", err, groupIDs(gs), len(*reqs)-n)
	}
	gs, err = exg.FetchGroups(banexg.GroupSector, map[string]interface{}{paramScheme: "SW2014", paramLevel: "L3"})
	if err != nil || len(gs) != 1 || gs[0].Group != "sector:SW2014:850111.SI" || last(reqs).Params["src"] != "SW2014" {
		t.Fatalf("scheme %v %v %+v", err, groupIDs(gs), last(reqs))
	}
	_, err = exg.FetchGroups(banexg.GroupSector, map[string]interface{}{paramLevel: "4"})
	wantCode(t, "level", err, errs.CodeParamInvalid)

	gs, err = exg.FetchGroups(banexg.GroupFlag, nil)
	if err != nil || !slices.Equal(groupIDs(gs), []string{"flag:risk_warning"}) {
		t.Fatalf("flag groups %v %v", err, groupIDs(gs))
	}
	_, err = exg.FetchGroups("theme", nil)
	wantCode(t, "kind", err, errs.CodeParamInvalid)

	// a scheme without rows is an error and is not cached
	exg, reqs = stubServer(t, map[string]string{MethodIndexClass: table(classifyFields)})
	for range 2 {
		_, err = exg.FetchGroups(banexg.GroupSector, nil)
		wantCode(t, "empty scheme", err, errs.CodeNotSupport)
	}
	if a, b := (*reqs)[len(*reqs)-2], last(reqs); a.API != MethodIndexClass || b.API != MethodIndexClass {
		t.Fatalf("empty table was cached: %+v %+v", a, b)
	}
}

func TestIndexSnapshots(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	// times of day inside the range dates must not move the dates
	res, err := exg.FetchConstituents("index:399300.SZ", day("20180901")+3600_000, day("20180930")+3600_000, nil)
	if err != nil || !res.Snapshot || res.Group != "index:399300.SZ" || len(res.Intervals) != 0 || len(res.Snapshots) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if r := last(reqs); r.API != MethodIndexWeight || r.Params["index_code"] != "399300.SZ" || r.Params["start_date"] != "20180901" ||
		r.Params["end_date"] != "20180930" || r.Fields != weightFields {
		t.Fatalf("request %+v", r)
	}
	first, second := res.Snapshots[0], res.Snapshots[1]
	if first.Time != 1535904000000 || second.Time != day("20180928") { // 2018-09-03 00:00 Beijing
		t.Fatalf("times %d %d", first.Time, second.Time)
	}
	syms := func(s *banexg.GroupSnapshot) []string {
		var res []string
		for _, m := range s.Members {
			if m.Start != 0 || m.End != 0 {
				t.Fatalf("snapshot member with interval %+v", m)
			}
			res = append(res, m.Symbol)
		}
		return res
	}
	// 000002.SZ leaves and 601318.SH joins between the two lists; weights are percent in the source
	if !slices.Equal(syms(first), []string{"000001.SZ", "000002.SZ", "600519.SH"}) || !near(first.Members[0].Weight, 0.008656) ||
		!slices.Equal(syms(second), []string{"000001.SZ", "600519.SH", "601318.SH"}) || !near(second.Members[2].Weight, 0.070321) {
		t.Fatalf("members %v %v %+v", syms(first), syms(second), first.Members[0])
	}
	if _, err = exg.FetchConstituents("index:399300.SZ", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if p := last(reqs).Params; p["start_date"] != nil || p["end_date"] != nil || len(p) != 1 {
		t.Fatalf("unbounded request %v", p)
	}
	// a source that has nothing for the range still answers as a snapshot source
	exg, _ = stubServer(t, map[string]string{MethodIndexWeight: table(weightFields)})
	res, err = exg.FetchConstituents("index:000300.SH", 0, 0, nil)
	if err != nil || !res.Snapshot || len(res.Snapshots) != 0 {
		t.Fatalf("empty %v %+v", err, res)
	}
}

func TestIndexSnapshotPaging(t *testing.T) {
	setCap(t, MethodIndexWeight, 4)
	row := func(con, date string, w float64) string {
		return fmt.Sprintf(`["000300.SH","%s","%s",%v]`, con, date, w)
	}
	exg, _ := stubServer(t, nil)
	// the first page is full and cut inside 20180831: only one of its three constituents arrived
	reqs := serveWith(t, exg, func(r recorded) string {
		switch r.Params["end_date"] {
		case "20180930":
			return table(weightFields, row("600519.SH", "20180928", 50), row("000001.SZ", "20180928", 30), row("601318.SH", "20180928", 20),
				row("600519.SH", "20180831", 40))
		case "20180831":
			return table(weightFields, row("600519.SH", "20180831", 40), row("000001.SZ", "20180831", 35), row("000002.SZ", "20180831", 25))
		}
		return table(weightFields)
	})
	res, err := exg.FetchConstituents("index:000300.SH", day("20180801"), day("20180930"), nil)
	if err != nil || len(res.Snapshots) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if len(*reqs) != 2 || (*reqs)[1].Params["end_date"] != "20180831" || (*reqs)[1].Params["start_date"] != "20180801" ||
		(*reqs)[1].Params["index_code"] != "000300.SH" {
		t.Fatalf("requests %+v", *reqs)
	}
	for i, want := range []string{"20180831", "20180928"} {
		s := res.Snapshots[i]
		sum := 0.0
		for _, m := range s.Members {
			sum += m.Weight
		}
		if cnTime(s.Time, dayLayout) != want || len(s.Members) != 3 || !near(sum, 1) {
			t.Fatalf("snapshot %d: %s %d members, weights sum %v", i, cnTime(s.Time, dayLayout), len(s.Members), sum)
		}
	}

	// a full page of one date cannot be told from a cut list: an error, on the first page or a later one
	oneDay := table(weightFields, row("a.SH", "20180831", 25), row("b.SH", "20180831", 25), row("c.SH", "20180831", 25), row("d.SH", "20180831", 25))
	for _, firstPage := range []string{oneDay, table(weightFields, row("a.SH", "20180928", 50), row("b.SH", "20180928", 50),
		row("a.SH", "20180831", 25), row("b.SH", "20180831", 25))} {
		exg, _ = stubServer(t, nil)
		reqs = serveWith(t, exg, func(r recorded) string {
			if r.Params["end_date"] == nil {
				return firstPage
			}
			return oneDay
		})
		_, err = exg.FetchConstituents("index:000300.SH", 0, 0, nil)
		wantCode(t, "single date page", err, errs.CodeInvalidResponse)
		if n := len(*reqs); n > 2 || last(reqs).Params["end_date"] != nil && last(reqs).Params["end_date"] != "20180831" {
			t.Fatalf("requests %+v", *reqs)
		}
	}
}

func TestSectorMembers(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	res, err := exg.FetchConstituents("sector:SW2021:850111.SI", 0, 0, nil)
	if err != nil || res.Snapshot || len(res.Snapshots) != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	// the stub answers the current (Y) and past (N) request with the same rows: repeated rows are dropped,
	// the two memberships of 600313.SH are kept
	want := []string{"000713.SZ 19970422-20210730", "000998.SZ 20000531-", "600313.SH 20010119-20110301",
		"600354.SH 20040115-", "600313.SH 20150701-"}
	if got := memberStrs(res.Intervals); !slices.Equal(got, want) {
		t.Fatalf("intervals %v", got)
	}
	a, b := (*reqs)[len(*reqs)-2], last(reqs)
	if a.API != MethodIndexMember || a.Params["l3_code"] != "850111.SI" || a.Params["is_new"] != "Y" || b.Params["is_new"] != "N" ||
		b.Params["l3_code"] != "850111.SI" || a.Params["limit"] != float64(defPageCap) || a.Params["offset"] != float64(0) ||
		a.Params["l1_code"] != nil || a.Fields != memberFields || (*reqs)[len(*reqs)-3].API != MethodIndexClass {
		t.Fatalf("requests %+v %+v", a, b)
	}
	// the level of the sector picks the code parameter; the classification is not requested again
	n := len(*reqs)
	for code, key := range map[string]string{"801010.SI": "l1_code", "801016.SI": "l2_code"} {
		if _, err = exg.FetchConstituents("sector:SW2021:"+code, 0, 0, nil); err != nil {
			t.Fatal(err)
		}
		if r := last(reqs); r.API != MethodIndexMember || r.Params[key] != code || r.Params["l3_code"] != nil {
			t.Fatalf("%s request %+v", code, r)
		}
	}
	if len(*reqs) != n+4 {
		t.Fatalf("%d requests", len(*reqs)-n)
	}
	// only intervals overlapping [since, until]; End is the first day outside
	for _, c := range []struct {
		since, until string
		want         []string
	}{
		{"20210730", "", []string{want[1], want[3], want[4]}},
		{"20210729", "", []string{want[0], want[1], want[3], want[4]}},
		{"", "20010119", []string{want[0], want[1], want[2]}},
		{"", "20010118", []string{want[0], want[1]}},
		{"20110301", "20150630", []string{want[0], want[1], want[3]}},
	} {
		res, err = exg.FetchConstituents("sector:SW2021:850111.SI", day(c.since), day(c.until), nil)
		if err != nil || !slices.Equal(memberStrs(res.Intervals), c.want) {
			t.Fatalf("%s..%s: %v %v", c.since, c.until, err, memberStrs(res.Intervals))
		}
	}
	n = len(*reqs)
	_, err = exg.FetchConstituents("sector:SW2014:801010.SI", 0, 0, nil)
	wantCode(t, "other scheme", err, errs.CodeNotSupport)
	if len(*reqs) != n {
		t.Fatal("a request was sent for an unsupported scheme")
	}
	for _, group := range []string{"sector:SW2021:999999.SI", "sector:SW2021", "sector:", "index:", "flag:suspended", "flag:", "theme:x", "risk_warning", ""} {
		_, err = exg.FetchConstituents(group, 0, 0, nil)
		wantCode(t, group, err, errs.CodeNotSupport)
	}
	if len(*reqs) != n {
		t.Fatalf("unknown groups sent %d requests", len(*reqs)-n)
	}
}

func TestRiskName(t *testing.T) {
	for name, want := range map[string]bool{
		"ST自仪": true, "*ST自仪": true, "SST中纺": true, "S*ST兰光": true, " *ST 国华 ": true, "st东海A": true, "*ST长生退": true,
		"自仪股份": false, "S佳通": false, "平安银行": false, "中国ST测试": false, "BEST科技": false, "N*ST": false, "退市长油": false,
		"S T": false, "**ST": false, "": false,
	} {
		if riskName(name) != want {
			t.Errorf("riskName(%q) = %v", name, !want)
		}
	}
}

func TestRiskWarnings(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	res, err := exg.FetchConstituents("flag:risk_warning", 0, 0, nil)
	if err != nil || res.Snapshot {
		t.Fatalf("%v %+v", err, res)
	}
	// "ST自仪" until 20060426 directly followed by "*ST自仪" (a repeated row) until 20070513: one interval that ends
	// the day after the last day of the name; "*ST国华" is still in use
	want := []string{"600848.SH 20010508-20070514", "000004.SZ 20220506-"}
	if got := memberStrs(res.Intervals); !slices.Equal(got, want) {
		t.Fatalf("intervals %v", got)
	}
	if r := last(reqs); r.API != MethodNameChange || r.Params["ts_code"] != nil || r.Params["limit"] != float64(defPageCap) ||
		r.Params["offset"] != float64(0) || r.Fields != nameFields {
		t.Fatalf("request %+v", r)
	}
	for _, c := range []struct {
		since, until string
		want         []string
	}{
		{"20070514", "", want[1:]}, {"20070513", "", want}, {"", "20220505", want[:1]}, {"", "20220506", want},
		{"20100101", "20200101", nil}, {"", "20010507", nil}, {"20050101", "20050102", want[:1]},
	} {
		res, err = exg.FetchConstituents("flag:risk_warning", day(c.since), day(c.until), nil)
		if err != nil || !slices.Equal(memberStrs(res.Intervals), c.want) {
			t.Fatalf("%s..%s: %v %v", c.since, c.until, err, memberStrs(res.Intervals))
		}
	}
}

func TestRiskWarningPaging(t *testing.T) {
	setCap(t, MethodNameChange, 3)
	row := func(code, name, start, end string) string {
		if end = `"` + end + `"`; end == `""` {
			end = "null"
		}
		return fmt.Sprintf(`["%s","%s","%s",%s,null,""]`, code, name, start, end)
	}
	rows := []string{
		row("000010.SZ", "*ST美丽", "20210501", ""),        // open, and repeated on the next page
		row("000010.SZ", "ST美丽", "20200430", "20210430"), // touches the next name: one interval
		row("000020.SZ", "ST华发", "20190101", "20190630"), // left the warning ...
		row("000020.SZ", "深华发A", "20190701", "20220430"), //
		row("000020.SZ", "ST华发", "20220505", "20230101"), // ... and came back after a gap: two intervals
		row("000010.SZ", "*ST美丽", "20210501", ""),
		row("000030.SZ", "ST富奥", "20180101", ""), // no end date, but a later name: ends when that name starts
		row("000030.SZ", "富奥股份", "20180901", ""),
	}
	exg, _ := stubServer(t, nil)
	reqs := serveWith(t, exg, func(r recorded) string {
		from := min(int(r.Params["offset"].(float64)), len(rows))
		return table(nameFields, rows[from:min(from+int(r.Params["limit"].(float64)), len(rows))]...)
	})
	res, err := exg.FetchConstituents("flag:risk_warning", 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := memberStrs(res.Intervals); !slices.Equal(got, []string{"000030.SZ 20180101-20180901", "000020.SZ 20190101-20190701",
		"000010.SZ 20200430-", "000020.SZ 20220505-20230102"}) {
		t.Fatalf("intervals %v", got)
	}
	var offsets []float64
	for _, r := range *reqs {
		if r.API != MethodNameChange || r.Params["limit"] != float64(3) {
			t.Fatalf("request %+v", r)
		}
		offsets = append(offsets, r.Params["offset"].(float64))
	}
	if !slices.Equal(offsets, []float64{0, 3, 6}) {
		t.Fatalf("offsets %v", offsets)
	}
}
