package banexg

import "testing"

func TestNYTimeHelpers(t *testing.T) {
	if d := DateStr(DateMS("2026-03-08", NYLoc), NYLoc); d != "2026-03-08" || DateMS("bad", NYLoc) != 0 {
		t.Fatalf("date round trip: %s", d)
	}
	// DST starts 2026-03-08: 9:30 is 13:30 UTC on that day and 14:30 UTC the day before
	if got := ClockMS("2026-03-08", NYLoc, USOpenMin); got != DateMS("2026-03-08", NYLoc)+(USOpenMin-60)*msPerMin {
		t.Fatalf("open on DST day: %d", got)
	}
	if got, want := ClockMS("2026-12-07", NYLoc, -180), DateMS("2026-12-06", NYLoc)+21*60*msPerMin; got != want {
		t.Fatalf("prev day 21:00: %d != %d", got, want)
	}
	if args := map[string]interface{}{ParamAdjust: "x"}; func() bool { _, err := PopAdjust(args); return err == nil }() {
		t.Fatal("invalid adjust accepted")
	}
	args := map[string]interface{}{ParamAdjust: AdjPre}
	if a, err := PopAdjust(args); err != nil || a != AdjPre || len(args) != 0 {
		t.Fatalf("pop adjust: %q %v %v", a, err, args)
	}
}
