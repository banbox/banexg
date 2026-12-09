package banexg

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestTickAtAndPrecPrice(t *testing.T) {
	e := &Exchange{}
	hk := &Market{Precision: &Precision{Price: 0.01, ModePrice: PrecModeTickSize},
		Ticks: []PriceTick{{Upto: 0.25, Tick: 0.001}, {Upto: 0.5, Tick: 0.005}, {Upto: 10, Tick: 0.01}, {Tick: 0.05}}}
	for _, c := range []struct{ price, tick float64 }{{0.1, 0.001}, {0.25, 0.005}, {9.99, 0.01}, {10, 0.05}, {1000, 0.05}} {
		if got := hk.TickAt(c.price); got != c.tick {
			t.Errorf("TickAt(%v)=%v want %v", c.price, got, c.tick)
		}
	}
	if got, err := e.PrecPrice(hk, 12.34); err != nil || got != 12.35 { // 12.34/0.05 rounds to 12.35 (not the 0.01 of Precision)
		t.Errorf("tiered %v %v", got, err)
	}
	if got, err := e.PrecPrice(hk, 0.2504); err != nil || got != 0.25 {
		t.Errorf("tier edge %v %v", got, err)
	}
	// without a table: the tick size of Precision in tick mode, 0 otherwise; PrecPrice follows Precision
	plain := &Market{Precision: &Precision{Price: 0.5, ModePrice: PrecModeTickSize}}
	if plain.TickAt(7) != 0.5 || (&Market{Precision: &Precision{Price: 2, ModePrice: PrecModeDecimalPlace}}).TickAt(7) != 0 {
		t.Error("TickAt without table")
	}
	if got, err := e.PrecPrice(plain, 7.3); err != nil || got != 7.5 {
		t.Errorf("plain %v %v", got, err)
	}
}

func TestSessionsOn(t *testing.T) {
	const mon, fri = 1 << time.Monday, 1 << time.Friday
	m := &Market{TimeZone: TZNewYork, Sessions: []SessionSpec{
		{Kind: SessionRegular, Start: USOpenMin, End: USCloseMin},
		{Kind: SessionNight, Days: mon | fri, Start: 21 * 60, End: 26 * 60},
	}}
	// 2026-03-06 is a Friday, 2026-03-08 the US DST start (Sunday), 2026-03-09 a Monday
	got := m.SessionsOn("2026-03-06")
	if len(got) != 2 || got[1].Kind != SessionNight || got[1].End-got[1].Start != 5*3600000 {
		t.Fatalf("friday: %+v", got)
	}
	if got[0].Start != DateMS("2026-03-06", NYLoc)+USOpenMin*msPerMin {
		t.Errorf("open %d", got[0].Start)
	}
	if got = m.SessionsOn("2026-03-08"); len(got) != 1 || got[0].Start != DateMS("2026-03-08", NYLoc)+(USOpenMin-60)*msPerMin {
		t.Errorf("DST day: %+v", got)
	}
	if got = m.SessionsOn("2026-03-10"); len(got) != 1 || got[0].Kind != SessionRegular { // Tuesday: no night
		t.Errorf("tuesday: %+v", got)
	}
	if m.SessionsOn("bad") != nil || (&Market{}).SessionsOn("2026-03-06") != nil {
		t.Error("invalid date or no sessions")
	}
}

func TestMarketJSONRoundTrip(t *testing.T) {
	m := &Market{ID: "x", TimeZone: TZNewYork, Underlying: "ES", MarginRate: 0.05, Precision: &Precision{Price: 0.01},
		Sessions: []SessionSpec{{Kind: SessionNight, Days: 3, Start: 1260, End: 1590}},
		Ticks:    []PriceTick{{Upto: 1, Tick: 0.001}, {Tick: 0.01}},
		Stock:    &StockSpec{LotSize: 100, Fractional: true, ISIN: "US0378331005"},
		Futures:  &FutureSpec{DeliveryMonth: 202612}, Forex: &ForexSpec{PipSize: 0.0001},
		Bond: &BondInfo{Type: "Note", ISIN: "x"}}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back Market
	if err = json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m, &back) {
		t.Fatalf("round trip:\n%+v\n%+v", m, &back)
	}
	raw, _ = json.Marshal(&Market{})
	var empty Market
	json.Unmarshal(raw, &empty)
	if empty.Stock != nil || empty.Futures != nil || empty.Forex != nil || empty.Bond != nil {
		t.Errorf("sub structs must stay nil: %+v", empty)
	}
}
