package china

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// The local-minute Sessions must equal the UTC-clock ranges of the yml shifted by +8h, for every market.
func TestSessionSpecsMatchRanges(t *testing.T) {
	if err := loadRawMarkets(); err != nil {
		t.Fatal(err)
	}
	var nDay, nNight int
	check := func(code string, it *ItemMarket) {
		got, err := sessionSpecs(it.DayRanges, it.NightRanges)
		if err != nil {
			t.Fatal(err)
		}
		day, _ := utils.ParseTimeRanges(it.DayRanges, banexg.LocUTC)
		night, _ := utils.ParseTimeRanges(it.NightRanges, banexg.LocUTC)
		if len(got) != len(day)+len(night) {
			t.Fatalf("%s: %d specs for %d+%d ranges", code, len(got), len(day), len(night))
		}
		for i, s := range got {
			want, kind := day, banexg.SessionRegular
			if i >= len(day) {
				want, kind, i = night, banexg.SessionNight, i-len(day)
			}
			if s.Kind != kind || int64(s.Start-480)*60000 != want[i][0] || int64(s.End-480)*60000 != want[i][1] {
				t.Fatalf("%s: %+v vs %v", code, s, want[i])
			}
		}
		nDay, nNight = nDay+len(day), nNight+len(night)
	}
	for k, it := range ctMarkets {
		check(k, it)
	}
	if nDay == 0 || nNight == 0 {
		t.Fatalf("no ranges checked: %d %d", nDay, nNight)
	}
	s, _ := sessionSpecs([]string{"01:00-02:15"}, []string{"13:00-18:30"})
	if s[0] != (banexg.SessionSpec{Kind: banexg.SessionRegular, Start: 540, End: 615}) ||
		s[1] != (banexg.SessionSpec{Kind: banexg.SessionNight, Start: 1260, End: 1590}) {
		t.Fatalf("%+v", s)
	}
}
