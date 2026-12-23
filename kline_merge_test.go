package banexg

import "testing"

func TestMergeKlinesOpensDaysAtUTCMidnight(t *testing.T) {
	const hour, day = int64(3600000), int64(86400000)
	start := 20000 * day
	var rows []*Kline
	for i := int64(0); i < 30; i++ {
		rows = append(rows, &Kline{Time: start + i*hour, Open: float64(i), High: float64(i + 2), Low: float64(i - 1), Close: float64(i + 1), Volume: 1})
	}
	got := MergeKlines(rows, day)
	if len(got) != 2 || got[0].Time != start || got[1].Time != start+day ||
		*got[0] != (Kline{Time: start, Open: 0, High: 25, Low: -1, Close: 24, Volume: 24}) || got[1].Open != 24 || got[1].Volume != 6 {
		t.Fatalf("%+v %+v", got[0], got[len(got)-1])
	}
}
