package banexg

import (
	"maps"
	"sync"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FillProgress tracks the size and the executed amount of live orders so that fill streams (which carry no
// cumulative state) can flag the last fill of an order. Keys are order ids.
type FillProgress struct {
	lock  sync.Mutex
	state map[string]*[2]float64 // total, filled
}

func (p *FillProgress) entry(id string) *[2]float64 {
	if p.state == nil {
		p.state = map[string]*[2]float64{}
	}
	st := p.state[id]
	if st == nil {
		st = &[2]float64{}
		p.state[id] = st
	}
	return st
}

// SetTotal records the order size learned from an order update.
func (p *FillProgress) SetTotal(id string, total float64) {
	p.lock.Lock()
	p.entry(id)[0] = total
	p.lock.Unlock()
}

// Drop forgets a finished order.
func (p *FillProgress) Drop(id string) {
	p.lock.Lock()
	delete(p.state, id)
	p.lock.Unlock()
}

// AddFill adds an executed size and returns the cumulative filled size and the order state: filled once the
// cumulative size reaches the recorded size (the order is then forgotten), else part_filled.
func (p *FillProgress) AddFill(id string, size float64) (float64, string) {
	p.lock.Lock()
	defer p.lock.Unlock()
	st := p.entry(id)
	st[1] = utils.RoundTo(st[1]+size, 8)
	if st[0] > 0 && st[1] >= st[0]-1e-12 {
		delete(p.state, id)
		return st[1], OdStatusFilled
	}
	return st[1], OdStatusPartFilled
}

type fillState struct {
	filled, cost, fee float64
	ts                int64 // last update, ms
}

// Records of orders that never reach a terminal push (cancelled elsewhere, dropped connection) are evicted once
// they are older than fillStaleMs and the table holds more than fillSweepLen records.
const (
	fillStaleMs  = 24 * 3600 * 1000
	fillSweepLen = 1024
)

// FillTracker remembers the cumulative fill of each order so order pushes can be turned into per-fill MyTrades.
// The price of a fill is the Cost delta over the Filled delta, so pushed orders must follow the Order.Cost convention
// (Cost = Filled x Average, no contract multiplier); with Cost 0 the order's Average is used. Inverse contracts
// (Cost is the quote face value, which says nothing about the price) always use the order's Average, so their
// per-fill price is the cumulative average; the exchange object must then provide GetMarket to find the market.
type FillTracker struct {
	lock  sync.Mutex
	fills map[string]*fillState
}

// marketOfOrder finds the market of an order through the exchange's GetMarket, nil when it cannot.
func marketOfOrder(exg interface{}, o *Order) *Market {
	if g, ok := exg.(interface {
		GetMarket(string) (*Market, *errs.Error)
	}); ok {
		if m, err := g.GetMarket(o.Symbol); err == nil {
			return m
		}
	}
	return nil
}

// MyTrade turns a pushed order snapshot into a MyTrade for the quantity filled since the last push, or for a
// terminal order that has no new fill; other pushes yield nil. A seed snapshot only records the cumulative state.
func (t *FillTracker) MyTrade(exg interface{}, o *Order, seed bool) *MyTrade {
	done := IsOrderDone(o.Status)
	fee := 0.0
	if o.Fee != nil {
		fee = o.Fee.Cost
	}
	t.lock.Lock()
	if t.fills == nil {
		t.fills = map[string]*fillState{}
	}
	prev := t.fills[o.ID]
	if prev == nil {
		prev = &fillState{}
	}
	delta := o.Filled - prev.filled
	if done {
		delete(t.fills, o.ID)
	} else if delta > 0 {
		now := time.Now().UnixMilli()
		if len(t.fills) >= fillSweepLen {
			maps.DeleteFunc(t.fills, func(_ string, st *fillState) bool { return now-st.ts > fillStaleMs })
		}
		t.fills[o.ID] = &fillState{filled: o.Filled, cost: o.Cost, fee: fee, ts: now}
	}
	t.lock.Unlock()
	if seed || delta <= 0 && !done {
		return nil
	}
	amount, price, cost := delta, o.Average, o.Cost-prev.cost
	market := marketOfOrder(exg, o)
	if delta > 0 && cost > 0 && (market == nil || !market.Inverse) {
		price = cost / delta
	} else if delta <= 0 {
		amount, price = o.Amount, o.Price // terminal order without new fill
	}
	var tradeFee *Fee
	if o.Fee != nil && fee-prev.fee != 0 {
		tradeFee = &Fee{Currency: o.Fee.Currency, Cost: fee - prev.fee}
	}
	return &MyTrade{
		Trade: Trade{
			ID: o.ID + ":" + utils.FmtFloat(o.Filled), Symbol: o.Symbol, Side: o.Side, Type: o.Type, Amount: amount,
			Price: price, Cost: FillCost(market, amount, price), Order: o.ID, Timestamp: NormalizeOrderTimestamp(exg, o, 0),
			Fee: tradeFee, Info: o.Info,
		},
		Filled: o.Filled, ClientID: o.ClientOrderID, Average: o.Average, State: o.Status,
		PosSide: o.PositionSide, ReduceOnly: o.ReduceOnly, Info: o.Info,
	}
}
