package banexg

import (
	"regexp"
	"testing"
	"time"
)

func TestMicTable(t *testing.T) {
	re := regexp.MustCompile(`^[A-Z0-9]{4}$`)
	zones := make(map[string]string) // suffix -> zone: one suffix is one market
	for _, m := range micList {
		if !re.MatchString(m.MIC) || m.Suffix == "" {
			t.Errorf("bad entry %+v", m)
		}
		if _, err := time.LoadLocation(m.TimeZone); err != nil {
			t.Errorf("%s: %v", m.MIC, err)
		}
		if z, ok := zones[m.Suffix]; ok && z != m.TimeZone {
			t.Errorf("suffix %s has zones %s and %s", m.Suffix, z, m.TimeZone)
		}
		zones[m.Suffix] = m.TimeZone
	}
	if len(micByCode) != len(micList) {
		t.Error("duplicate MIC")
	}
}

func TestMicLookup(t *testing.T) {
	if m := MicOf("XKOS"); m == nil || m.Suffix != "KQ" || m.TimeZone != "Asia/Seoul" {
		t.Errorf("XKOS: %+v", m)
	}
	if MicOf("XXXX") != nil || MicsOfSuffix("ZZ") != nil {
		t.Error("unknown must be nil")
	}
	us := MicsOfSuffix("US")
	if len(us) != 6 { // XNAS XNYS ARCX XASE BATS OTCM
		t.Fatalf("US has %d MICs", len(us))
	}
	for _, m := range us {
		if m.TimeZone != "America/New_York" {
			t.Errorf("%+v", m)
		}
	}
	// the library convention of the symbol suffix
	for mic, suffix := range map[string]string{"XHKG": "HK", "XSHG": "SH", "XSHE": "SZ", "XKRX": "KS", "XNSE": "NS", "XTKS": "JP"} {
		if m := MicOf(mic); m == nil || m.Suffix != suffix {
			t.Errorf("%s: %+v want %s", mic, m, suffix)
		}
	}
}

func TestSetMic(t *testing.T) {
	m := &Market{}
	if SetMic(m, "XHKG") == nil || m.ExgReal != "XHKG" || m.TimeZone != "Asia/Hong_Kong" ||
		len(m.Sessions) != 2 || m.Sessions[1] != (SessionSpec{Kind: SessionRegular, Start: 13 * 60, End: 16 * 60}) {
		t.Errorf("XHKG: %+v", m)
	}
	m = &Market{}
	if SetMic(m, "XNYS"); m.TimeZone != TZNewYork || len(m.Sessions) != 1 || m.Sessions[0] != (SessionSpec{Kind: SessionRegular, Start: 570, End: 960}) {
		t.Errorf("XNYS: %+v", m)
	}
	m = &Market{}
	if SetMic(m, "XXXX") != nil || m.ExgReal != "XXXX" || m.TimeZone != "" || m.Sessions != nil {
		t.Errorf("unknown: %+v", m)
	}
	if MicOf("XKRX").Loc().String() != "Asia/Seoul" || MicOf("OTCM").Sessions != nil {
		t.Error("loc or unverified day")
	}
}
