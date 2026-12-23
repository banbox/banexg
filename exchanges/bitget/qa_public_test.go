package bitget

import "testing"

// The plain Bitget day/week/month granularities open at 16:00 UTC; every venue's daily bar opens at 00:00 UTC.
func TestDailyGranularitiesOpenAtUTCMidnight(t *testing.T) {
	for tf, want := range map[string]string{"6h": "6Hutc", "12h": "12Hutc", "1d": "1Dutc", "3d": "3Dutc", "1w": "1Wutc", "1M": "1Mutc"} {
		if timeFrameMap[tf] != want || spotTimeFrameMap[tf] != want {
			t.Errorf("%s: mix %s spot %s", tf, timeFrameMap[tf], spotTimeFrameMap[tf])
		}
	}
}
