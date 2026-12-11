package tushare

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var riskGroup = banexg.GroupID(banexg.GroupFlag, banexg.FlagRiskWarning)

// FetchGroups lists the groups FetchConstituents serves: the loaded index markets (GroupIndex), the sectors of a
// classification from index_classify (GroupSector; params scheme = src, default SW2021, and level L1/L2/L3) and
// the risk warning flag (GroupFlag). Sorted by group id.
func (e *Tushare) FetchGroups(kind string, params map[string]interface{}) ([]*banexg.GroupInfo, *errs.Error) {
	var res []*banexg.GroupInfo
	switch kind {
	case banexg.GroupIndex:
		markets, err := e.LoadMarkets(false, nil)
		if err != nil {
			return nil, err
		}
		for _, m := range markets {
			if m.Asset == banexg.AssetIndex {
				name, _ := m.Info.Get("name").(string)
				res = append(res, &banexg.GroupInfo{Group: banexg.GroupID(kind, m.Symbol), Name: name, Info: m.Info})
			}
		}
	case banexg.GroupSector:
		level := utils.GetMapVal(params, paramLevel, "")
		if level != "" && levelOf(level) == 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid %s %q: L1, L2 or L3", paramLevel, level)
		}
		all, err := e.sectorsOf(utils.GetMapVal(params, paramScheme, schemeSW2021))
		if err != nil {
			return nil, err
		}
		for _, g := range all {
			if level == "" || g.Level == levelOf(level) {
				item := *g // the cached table stays private
				res = append(res, &item)
			}
		}
	case banexg.GroupFlag:
		res = []*banexg.GroupInfo{{Group: riskGroup, Name: "risk warning (ST)"}}
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid group kind %q", kind)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Group < res[j].Group })
	return res, nil
}

// levelOf parses the index_classify level L1..L3 (0 when invalid).
func levelOf(s string) int {
	if len(s) == 2 && s[0] == 'L' && s[1] >= '1' && s[1] <= '3' {
		return int(s[1] - '0')
	}
	return 0
}

// sectorsOf returns every sector of a classification scheme (index_classify src) with its level and parent. The
// table is fetched once per scheme and kept for the life of the adapter: do not modify the result.
func (e *Tushare) sectorsOf(src string) ([]*banexg.GroupInfo, *errs.Error) {
	return e.sectors.Get(src, nil, func() ([]*banexg.GroupInfo, *errs.Error) {
		rows, err := e.query("FetchGroups", MethodIndexClass, map[string]interface{}{"src": src}, classifyFields)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, errs.NewMsg(errs.CodeNotSupport, "tushare index_classify has no sectors for scheme %q", src)
		}
		id := func(code string) string { return banexg.GroupID(banexg.GroupSector, src, code) }
		byIndustry := make(map[string]string, len(rows)) // industry_code -> group id, to resolve parent_code
		for _, r := range rows {
			byIndustry[str(r, "industry_code")] = id(str(r, "index_code"))
		}
		res := make([]*banexg.GroupInfo, 0, len(rows))
		for _, r := range rows {
			res = append(res, &banexg.GroupInfo{Group: id(str(r, "index_code")), Name: str(r, "industry_name"),
				Parent: byIndustry[str(r, "parent_code")], Level: levelOf(str(r, "level")), Info: banexg.InfoOf(r)})
		}
		return res, nil
	})
}

// FetchConstituents returns the membership of a group (see FetchGroups) between since and until, both Beijing
// dates when > 0. Indexes answer with the snapshots index_weight publishes (Snapshot=true); sectors and the risk
// warning flag with intervals. Weights are decimal; all times are 00:00 Beijing time of the date.
func (e *Tushare) FetchConstituents(group string, since, until int64, params map[string]interface{}) (*banexg.Constituents, *errs.Error) {
	kind, id := banexg.SplitGroupID(group)
	res := &banexg.Constituents{Group: group}
	var err *errs.Error
	switch {
	case kind == banexg.GroupIndex && id != "":
		res.Snapshot = true
		res.Snapshots, err = e.indexSnapshots(id, since, until, params)
	case kind == banexg.GroupSector:
		res.Intervals, err = e.sectorMembers(id, params)
	case group == riskGroup:
		res.Intervals, err = e.riskWarnings(params)
	default:
		err = errs.NewMsg(errs.CodeNotSupport, "tushare does not serve group %q", group)
	}
	if err != nil {
		return nil, err
	}
	res.Intervals = clipMembers(res.Intervals, since, until)
	return res, nil
}

// clipMembers keeps the intervals [Start, End) that overlap [since, until] (<= 0: unbounded), drops repeated
// ones and sorts by Start then Symbol.
func clipMembers(items []*banexg.GroupMember, since, until int64) []*banexg.GroupMember {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		return a.End < b.End
	})
	var res []*banexg.GroupMember
	for _, m := range items {
		if m.End > 0 && m.End <= since || until > 0 && m.Start > until || len(res) > 0 && *res[len(res)-1] == *m {
			continue
		}
		res = append(res, m)
	}
	return res
}

func pageCap(method string) int {
	if size, ok := pageCaps[method]; ok {
		return size
	}
	return defPageCap
}

// indexSnapshots returns the constituent lists index_weight publishes for an index (monthly for most), one per
// trade_date in [since, until], ascending. weight is a percentage and becomes a decimal.
//
// A response is silently cut at the row limit of the interface, which its documentation (doc 96) does not state,
// so the smallest limit documented for any interface (defPageCap) is taken as "may be cut". A page that long is
// assumed to hold the newest rows: its oldest trade_date may be incomplete, is dropped and requested again as the
// end_date of the next page (fetchBack would step past it). A full page of a single date cannot be told from a cut
// one and is an error, never a shorter list: an index with defPageCap or more constituents cannot be served.
func (e *Tushare) indexSnapshots(code string, since, until int64, params map[string]interface{}) ([]*banexg.GroupSnapshot, *errs.Error) {
	args := utils.SafeParams(params)
	args["index_code"] = code
	if since > 0 {
		args["start_date"] = cnTime(since, dayLayout)
	}
	if until > 0 {
		args["end_date"] = cnTime(until, dayLayout)
	}
	days := make(map[string]map[string]float64) // trade_date -> con_code -> weight
	for {
		rows, err := e.query("FetchConstituents", MethodIndexWeight, args, weightFields)
		if err != nil {
			return nil, err
		}
		cut := "" // the oldest date of a full page
		if len(rows) >= pageCap(MethodIndexWeight) {
			for _, r := range rows {
				if d := str(r, "trade_date"); d != "" && (cut == "" || d < cut) {
					cut = d
				}
			}
		}
		kept := false
		for _, r := range rows {
			d, sym := str(r, "trade_date"), str(r, "con_code")
			if d == cut || parseCn(dayLayout, d) == 0 || sym == "" {
				continue
			}
			if days[d] == nil {
				days[d] = make(map[string]float64)
			}
			days[d][sym], kept = num(r, "weight")/100, true
		}
		if cut == "" {
			break
		}
		if !kept {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "tushare index_weight of %s on %s fills a page of %d rows: "+
				"the constituent list may be cut", code, cut, len(rows))
		}
		args["end_date"] = cut
	}
	res := make([]*banexg.GroupSnapshot, 0, len(days))
	for d, weights := range days {
		snap := &banexg.GroupSnapshot{Time: parseCn(dayLayout, d), Members: make([]*banexg.GroupMember, 0, len(weights))}
		for sym, w := range weights {
			snap.Members = append(snap.Members, &banexg.GroupMember{Symbol: sym, Weight: w})
		}
		sort.Slice(snap.Members, func(i, j int) bool { return snap.Members[i].Symbol < snap.Members[j].Symbol })
		res = append(res, snap)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res, nil
}

// fetchPaged reads every row of an interface with Tushare's generic limit/offset parameters, until a page is
// shorter than the page cap of the method.
func (e *Tushare) fetchPaged(method string, args map[string]interface{}, fields string) ([]Row, *errs.Error) {
	size := pageCap(method)
	args = utils.SafeParams(args)
	args["limit"] = size
	var all []Row
	for {
		args["offset"] = len(all)
		rows, err := e.query("FetchConstituents", method, args, fields)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < size {
			return all, nil
		}
	}
}

// sectorMembers returns every membership interval of a sector "<src>:<index_code>" from index_member_all, which
// only covers the SW2021 classification. The level of the sector (index_classify) selects l1_code/l2_code/l3_code.
// is_new defaults to Y (current members only), so past memberships (N) are requested as well.
func (e *Tushare) sectorMembers(id string, params map[string]interface{}) ([]*banexg.GroupMember, *errs.Error) {
	src, code, _ := strings.Cut(id, ":")
	if src != schemeSW2021 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tushare index_member_all only has the members of %s sectors, not %q", schemeSW2021, src)
	}
	sectors, err := e.sectorsOf(src)
	if err != nil {
		return nil, err
	}
	level, group := 0, banexg.GroupID(banexg.GroupSector, id)
	for _, g := range sectors {
		if g.Group == group {
			level = g.Level
		}
	}
	if level == 0 {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tushare index_classify has no %s sector %q", src, code)
	}
	var res []*banexg.GroupMember
	for _, isNew := range []string{"Y", "N"} {
		args := utils.SafeParams(params)
		args[fmt.Sprintf("l%d_code", level)], args["is_new"] = code, isNew
		rows, err := e.fetchPaged(MethodIndexMember, args, memberFields)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if sym := str(r, "ts_code"); sym != "" {
				res = append(res, &banexg.GroupMember{Symbol: sym, Start: parseCn(dayLayout, str(r, "in_date")),
					End: parseCn(dayLayout, str(r, "out_date"))})
			}
		}
	}
	return res, nil
}

// riskName reports whether a stock name carries a risk warning: the prefixes ST and *ST, also behind the S of a
// stock that has not completed the share structure reform (SST, S*ST). "ST" inside a name does not count.
func riskName(name string) bool {
	name = strings.ToUpper(strings.TrimSpace(name))
	for _, prefix := range []string{"ST", "*ST", "SST", "S*ST"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// riskWarnings derives the risk warning periods of every stock from its name history (namechange): each period a
// name with a risk prefix was in use is an interval from start_date to the day after end_date (the last day of the
// name); a name still in use ends at the next name of the stock, or is open. Touching and overlapping periods of
// one stock (ST followed by *ST, repeated rows) are one interval.
func (e *Tushare) riskWarnings(params map[string]interface{}) ([]*banexg.GroupMember, *errs.Error) {
	rows, err := e.fetchPaged(MethodNameChange, params, nameFields)
	if err != nil {
		return nil, err
	}
	type period struct {
		start, end int64
		risk       bool
	}
	bySym := make(map[string][]period)
	for _, r := range rows {
		sym, p := str(r, "ts_code"), period{start: parseCn(dayLayout, str(r, "start_date")), risk: riskName(str(r, "name"))}
		if end := parseCn(dayLayout, str(r, "end_date")); end > 0 {
			p.end = time.UnixMilli(end).In(cnLoc).AddDate(0, 0, 1).UnixMilli()
		}
		if sym != "" && p.start > 0 {
			bySym[sym] = append(bySym[sym], p)
		}
	}
	var res []*banexg.GroupMember
	for sym, periods := range bySym {
		sort.Slice(periods, func(i, j int) bool { return periods[i].start < periods[j].start })
		var cur *banexg.GroupMember
		for i, p := range periods {
			if !p.risk {
				continue
			}
			for _, next := range periods[i+1:] {
				if p.end == 0 && next.start > p.start {
					p.end = next.start
				}
			}
			if cur == nil || cur.End > 0 && p.start > cur.End {
				cur = &banexg.GroupMember{Symbol: sym, Start: p.start, End: p.end}
				res = append(res, cur)
			} else if cur.End > 0 && (p.end == 0 || p.end > cur.End) {
				cur.End = p.end
			}
		}
	}
	return res, nil
}
