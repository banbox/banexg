package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func TestBracketAtAndMaintMargin(t *testing.T) {
	info := &SymbolLvgBrackets{Brackets: []*LvgBracket{
		{BaseLvgBracket: BaseLvgBracket{Bracket: 1, MaintMarginRatio: 0.01}, Floor: 0, Capacity: 100},
		{BaseLvgBracket: BaseLvgBracket{Bracket: 2, MaintMarginRatio: 0.02, Cum: 1}, Floor: 100, Capacity: 200},
	}}
	for notional, tier := range map[float64]int{0: 1, 100: 1, 101: 2, 999: 2} {
		if row := info.BracketAt(notional); row == nil || row.Bracket != tier {
			t.Fatalf("notional %v: %+v, want tier %d", notional, row, tier)
		}
	}
	if v, err := info.MaintMargin(150); err != nil || v != 2 {
		t.Fatalf("maint %v %v", v, err)
	}
	if _, err := info.MaintMargin(-1); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("below first floor: %v", err)
	}
	var none *SymbolLvgBrackets
	if _, err := none.MaintMargin(1); err == nil || err.Code != errs.CodeDataNotFound {
		t.Fatalf("no tiers: %v", err)
	}
}

func TestLeverageCaches(t *testing.T) {
	var tiers LeverageTiers
	if tiers.HasBrackets() || tiers.CachedBrackets("a") != nil {
		t.Fatal("empty cache")
	}
	tiers.MergeBrackets(map[string]*SymbolLvgBrackets{"a": {Symbol: "a"}})
	tiers.MergeBrackets(map[string]*SymbolLvgBrackets{"b": {Symbol: "b"}})
	if !tiers.HasBrackets() || tiers.CachedBrackets("a") == nil || tiers.CachedBrackets("b") == nil {
		t.Fatal("merge must keep earlier keys")
	}
	acc, _ := newAccount("x", nil)
	e := &Exchange{Accounts: map[string]*Account{"x": acc}, DefAccName: "x"}
	e.SetCurLeverage("", "BTC", 9.6)
	e.SetCurLeverage("nobody", "BTC", 3)
	if e.CurLeverage("x", "BTC") != 10 || e.CurLeverage("nobody", "BTC") != 0 {
		t.Fatal("leverage cache")
	}
}

func TestOrderIDAndVenueCodes(t *testing.T) {
	for id, want := range map[string]int64{"bot_12": 12, "bot_12_3_x": 12, "other_12": 0, "bot_x": 0, "bot_-1": 0, "": 0} {
		if got := ParsePrefixedClientOrderID("bot", id); got != want {
			t.Fatalf("%q: %d, want %d", id, got, want)
		}
	}
	trade := &MyTrade{}
	trade.Info = InfoOf(map[string]interface{}{"aid": " 7 "})
	if got := CanonicalAlgoID(trade, "algoId", "aid"); got != "algo:7" {
		t.Fatalf("algo id %q", got)
	}
	trade.AlgoId = "algo:5"
	if got := CanonicalAlgoID(trade, "aid"); got != "algo:5" {
		t.Fatalf("algo id %q", got)
	}
	if StdHKCode("00700") != "0700" || StdHKCode("80700") != "80700" || utils.PadZero("700", 5) != "00700" {
		t.Fatal("hk codes")
	}
	if FutureExchangeOf("SHFE").MIC != "XSGE" || FutureExchangeOf("XCME").Code != "CME" || FutureExchangeOf("?").MIC != "" {
		t.Fatal("futures exchanges")
	}
	if DataStatusCode(402) != errs.CodeForbidden || DataStatusCode(500) != 0 {
		t.Fatal("status codes")
	}
}
