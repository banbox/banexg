package backpack

import (
	"testing"
	"time"
)

// The venue lists the running funding interval first; its end lies in the future and must not count as settled.
func TestFundingHistoryDropsRunningInterval(t *testing.T) {
	row := func(at time.Time) string {
		return `{"symbol":"BTC_USDC_PERP","fundingRate":"0.0001","intervalEndTimestamp":"` + at.UTC().Format("2006-01-02T15:04:05") + `"}`
	}
	now := time.Now().Truncate(time.Hour)
	body := "[" + row(now.Add(time.Hour)) + "," + row(now) + "," + row(now.Add(-time.Hour)) + "]"
	exg, _ := stubServer(t, map[string]route{"GET /api/v1/fundingRates": ok(body)})
	for _, since := range []int64{0, now.Add(-24 * time.Hour).UnixMilli()} {
		rows, err := exg.FetchFundingRateHistory("BTC/USDC:USDC", since, 0, nil)
		if err != nil || len(rows) != 2 || rows[1].Timestamp != now.UnixMilli() {
			t.Fatalf("since %d: %v %v", since, rows, err)
		}
	}
}
