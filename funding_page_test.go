package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestFundingBackwardRange(t *testing.T) {
	// a venue holding rows 1..10 that serves the newest 3 of [.., before]
	fetch := func(before int64) ([]*FundingRate, *errs.Error) {
		if before <= 0 {
			before = 10
		}
		var res []*FundingRate
		for ts := min(before, 10); ts > 0 && len(res) < 3; ts-- {
			res = append(res, &FundingRate{Timestamp: ts})
		}
		return res, nil
	}
	for _, c := range []struct {
		since, until int64
		limit        int
		first, last  int64
		n            int
	}{
		{since: 2, limit: 0, first: 2, last: 10, n: 9},
		{since: 2, until: 8, limit: 0, first: 2, last: 8, n: 7},
		{since: 2, limit: 4, first: 2, last: 5, n: 4},
		{since: 0, limit: 4, first: 7, last: 10, n: 4},
		{since: 0, limit: 0, first: 6, last: 10, n: 5}, // default 5
		{since: 20, limit: 0, n: 0},
	} {
		rows, err := FundingBackward(c.since, c.until, c.limit, 5, fetch)
		if err != nil || len(rows) != c.n || c.n > 0 && (rows[0].Timestamp != c.first || rows[c.n-1].Timestamp != c.last) {
			t.Errorf("%+v: n=%d %v", c, len(rows), err)
		}
	}
}
