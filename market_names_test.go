package banexg

import (
	"encoding/json"
	"testing"
)

func TestMarketNames(t *testing.T) {
	var m Market
	if m.NameIn(LangZh) != "" || m.Names != nil {
		t.Fatal("a market without names must report none")
	}
	m.SetName(LangZh, "  贵州茅台 ")
	m.SetName(LangEn, "")
	m.SetName("", "x")
	if len(m.Names) != 1 || m.NameIn(LangZh) != "贵州茅台" || m.NameIn(LangEn) != "" {
		t.Fatalf("names: %v", m.Names)
	}
	(*Market)(nil).SetName(LangEn, "x") // must not panic
	if (*Market)(nil).NameIn(LangEn) != "" {
		t.Fatal("nil market has no names")
	}
}

func TestNamesOf(t *testing.T) {
	if NamesOf() != nil || NamesOf(LangEn, " ", LangZh, "") != nil {
		t.Fatal("blank pairs must give nil")
	}
	got := NamesOf(LangZh, "平安银行", LangEn, "Ping An", LangZhHK, "", "dangling")
	if len(got) != 2 || got[LangZh] != "平安银行" || got[LangEn] != "Ping An" {
		t.Fatalf("names: %v", got)
	}
}

// Names survive the JSON form of the market cache and are omitted when empty.
func TestMarketNamesJSON(t *testing.T) {
	raw, err := json.Marshal(&Market{ID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	var plain map[string]any
	if err = json.Unmarshal(raw, &plain); err != nil {
		t.Fatal(err)
	}
	if _, ok := plain["names"]; ok {
		t.Fatalf("empty names must be omitted: %s", raw)
	}
	m := &Market{ID: "b", Names: NamesOf(LangZh, "中文", LangEn, "English")}
	raw, _ = json.Marshal(m)
	var back Market
	if err = json.Unmarshal(raw, &back); err != nil || back.NameIn(LangZh) != "中文" || back.NameIn(LangEn) != "English" {
		t.Fatalf("round trip: %v %v", err, back.Names)
	}
}
