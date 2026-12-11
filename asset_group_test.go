package banexg

import "testing"

func TestGroupID(t *testing.T) {
	for _, c := range []struct {
		kind  string
		parts []string
		group string
		id    string
	}{
		{GroupIndex, []string{"000300.SH"}, "index:000300.SH", "000300.SH"},
		{GroupSector, []string{"SW2021", "801010.SI"}, "sector:SW2021:801010.SI", "SW2021:801010.SI"},
		{GroupFlag, []string{FlagRiskWarning}, "flag:risk_warning", "risk_warning"},
	} {
		group := GroupID(c.kind, c.parts...)
		if kind, id := SplitGroupID(group); group != c.group || kind != c.kind || id != c.id {
			t.Errorf("GroupID(%s, %v) = %q, split into %q %q", c.kind, c.parts, group, kind, id)
		}
	}
	// no "<kind>:" prefix: the whole text is the id
	if kind, id := SplitGroupID("000300.SH"); kind != "" || id != "000300.SH" {
		t.Errorf("split without kind: %q %q", kind, id)
	}
	if kind, id := SplitGroupID("index:"); kind != GroupIndex || id != "" {
		t.Errorf("split empty id: %q %q", kind, id)
	}
}
