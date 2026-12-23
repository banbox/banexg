package banexg

import (
	"cmp"
	"math"
	"slices"

	"github.com/banbox/banexg/errs"
)

// The FetchFundingRateHistory range contract: rows are ascending; with since > 0 they start at the first row at or
// after since (limit <= 0: every row up to until/now, limit > 0: the first limit rows); without since they are the
// latest limit rows up to until. A venue that keeps a shorter history answers with what it still has.

const maxFundingPageCalls = 2000

// FundingAll is the row count that means "every row of the range".
const FundingAll = math.MaxInt32

// FundingWant turns the caller's since/limit into the number of rows to collect; def applies without since.
func FundingWant(since int64, limit, def int) int {
	if limit > 0 {
		return limit
	}
	if since > 0 {
		return FundingAll
	}
	return def
}

// FundingBackward reads a venue that answers with the newest rows of a window. fetch returns the next older page
// ending at before (inclusive, 0 = now); it may return rows newer than before, which are dropped, and an empty page
// ends the walk, as does one that reaches no further back.
func FundingBackward(since, until int64, limit, def int,
	fetch func(before int64) ([]*FundingRate, *errs.Error)) ([]*FundingRate, *errs.Error) {
	want := FundingWant(since, limit, def)
	var res []*FundingRate
	before, oldest := until, int64(math.MaxInt64)
	for calls := 0; ; calls++ {
		if calls == maxFundingPageCalls {
			return nil, errs.NewMsg(errs.CodeRunTime, "funding history did not reach since=%d in %d requests", since, calls)
		}
		rows, err := fetch(before)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		pageOldest := slices.MinFunc(rows, func(a, b *FundingRate) int { return cmp.Compare(a.Timestamp, b.Timestamp) }).Timestamp
		if pageOldest >= oldest {
			break
		}
		oldest = pageOldest
		for _, r := range rows {
			if r.Timestamp >= since && (until <= 0 || r.Timestamp <= until) {
				res = append(res, r)
			}
		}
		if oldest <= since || since <= 0 && len(res) >= want {
			break
		}
		before = oldest - 1
	}
	return TrimFunding(res, since, limit, def), nil
}

// TrimFunding sorts rows, drops repeated timestamps and keeps the end of the range the contract asks for.
func TrimFunding(rows []*FundingRate, since int64, limit, def int) []*FundingRate {
	slices.SortStableFunc(rows, func(a, b *FundingRate) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
	rows = slices.CompactFunc(rows, func(a, b *FundingRate) bool { return a.Timestamp == b.Timestamp })
	if want := FundingWant(since, limit, def); len(rows) > want {
		if since > 0 {
			return rows[:want]
		}
		return rows[len(rows)-want:]
	}
	return rows
}
