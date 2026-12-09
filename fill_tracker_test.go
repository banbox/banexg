package banexg

import (
	"fmt"
	"testing"
)

// the fill price comes from Cost/Filled deltas (Cost carries no contract multiplier); Cost 0 falls back to Average
func TestFillTrackerPrice(t *testing.T) {
	var ft FillTracker
	e := &Exchange{ExgInfo: &ExgInfo{}}
	od := func(filled, cost float64, status string) *Order {
		return &Order{ID: "1", Symbol: "ES2612", Side: OdSideBuy, Amount: 3, Filled: filled, Cost: cost, Average: cost / filled, Status: status}
	}
	mt := ft.MyTrade(e, od(1, 5000, OdStatusPartFilled), false)
	if mt == nil || mt.Amount != 1 || mt.Price != 5000 || mt.Cost != 5000 {
		t.Fatalf("first fill %+v", mt)
	}
	mt = ft.MyTrade(e, od(3, 5000+2*5010, OdStatusFilled), false)
	if mt == nil || mt.Amount != 2 || mt.Price != 5010 || mt.Cost != 2*5010 {
		t.Fatalf("second fill %+v", mt)
	}
	o := od(2, 0, OdStatusPartFilled)
	o.ID, o.Average = "2", 4990
	if mt = ft.MyTrade(e, o, false); mt == nil || mt.Price != 4990 || mt.Amount != 2 {
		t.Fatalf("average fallback %+v", mt)
	}
}

// records that stop updating without a terminal push are evicted, live ones kept
func TestFillTrackerEvictsStale(t *testing.T) {
	var ft FillTracker
	e := &Exchange{ExgInfo: &ExgInfo{}}
	part := func(id string) *Order {
		return &Order{ID: id, Amount: 2, Filled: 1, Cost: 10, Average: 10, Status: OdStatusPartFilled}
	}
	for i := 0; i < fillSweepLen; i++ {
		ft.MyTrade(e, part(fmt.Sprint("old", i)), false)
	}
	for _, st := range ft.fills {
		st.ts -= fillStaleMs + 1
	}
	ft.MyTrade(e, part("new"), false)
	if len(ft.fills) != 1 || ft.fills["new"] == nil {
		t.Fatalf("stale records kept: %d", len(ft.fills))
	}
}

// an inverse order's Cost is the quote face value: the fill price is the order's Average and Cost the face value
func TestFillTrackerInverse(t *testing.T) {
	var ft FillTracker
	e := &Exchange{ExgInfo: &ExgInfo{}}
	m := &Market{Symbol: "BTC/USD:BTC", Inverse: true, Contract: true, ContractSize: 1}
	e.AddMarkets(m)
	o := &Order{ID: "1", Symbol: m.Symbol, Amount: 500, Filled: 300, Cost: 300, Average: 60000, Status: OdStatusPartFilled}
	mt := ft.MyTrade(e, o, false)
	if mt == nil || mt.Amount != 300 || mt.Price != 60000 || mt.Cost != 300 {
		t.Fatalf("first fill %+v", mt)
	}
	o = &Order{ID: "1", Symbol: m.Symbol, Amount: 500, Filled: 500, Cost: 500, Average: 60100, Status: OdStatusFilled}
	if mt = ft.MyTrade(e, o, false); mt == nil || mt.Amount != 200 || mt.Price != 60100 || mt.Cost != 200 {
		t.Fatalf("second fill %+v", mt)
	}
}
