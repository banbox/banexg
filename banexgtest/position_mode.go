package banexgtest

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// PositionModeAccount simulates the position-mode semantics of a USD-M futures account (the rules Binance
// documents; other venues differ only in wording and codes), so that a test of an order path fails when the path
// sends what the venue would refuse:
//
//   - one-way mode: one net position per symbol; positionSide LONG/SHORT is refused (-4061); reduceOnly needs a
//     position to reduce on the opposite side (-2022).
//   - hedge mode: a long and a short position per symbol; every order must carry positionSide LONG or SHORT
//     (-4061 without), reduceOnly is not accepted at all (-1106), and a closing order (sell LONG / buy SHORT) larger
//     than the position it closes is refused (-2022).
//   - the mode cannot change while a position (-4068) or an open order (-4067) exists.
type PositionModeAccount struct {
	mu         sync.Mutex
	hedge      bool
	net        map[string]float64
	long       map[string]float64
	short      map[string]float64
	openOrders int
	// Orders records what the account accepted and Refused what it refused, in order.
	Orders  []PositionModeOrder
	Refused []PositionModeOrder
}

// PositionModeOrder is one order the account received.
type PositionModeOrder struct {
	Symbol, Side, PositionSide string
	ReduceOnly                 bool
	Qty                        float64
	Code                       int // 0 accepted, else the venue error code
}

// NewPositionModeAccount starts an account in hedge or one-way mode with no positions.
func NewPositionModeAccount(hedge bool) *PositionModeAccount {
	return &PositionModeAccount{hedge: hedge, net: map[string]float64{}, long: map[string]float64{}, short: map[string]float64{}}
}

// Hedged reports whether the account is in hedge mode.
func (a *PositionModeAccount) Hedged() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hedge
}

// SetOpenOrders sets how many orders rest on the book (a mode switch is refused while there are any).
func (a *PositionModeAccount) SetOpenOrders(n int) {
	a.mu.Lock()
	a.openOrders = n
	a.mu.Unlock()
}

// Position returns the long and short quantities of a symbol; in one-way mode the net position is long when
// positive and short (as a positive quantity) when negative.
func (a *PositionModeAccount) Position(symbol string) (long, short float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hedge {
		return a.long[symbol], a.short[symbol]
	}
	if n := a.net[symbol]; n > 0 {
		return n, 0
	} else {
		return 0, -n
	}
}

// Seed puts a position on the account without an order (an external position). Hedge mode keeps both sides; in
// one-way mode long and short net.
func (a *PositionModeAccount) Seed(symbol string, long, short float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hedge {
		a.long[symbol], a.short[symbol] = long, short
		return
	}
	a.net[symbol] = long - short
}

// Switch changes the mode like the venue: refused with a position (-4068) or an open order (-4067), a no-op
// answer (-4059) when the mode is already active. It returns the venue error code and message ("" = switched).
func (a *PositionModeAccount) Switch(hedge bool) (int, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hedge == hedge {
		return -4059, "No need to change position side."
	}
	for _, m := range []map[string]float64{a.net, a.long, a.short} {
		for _, v := range m {
			if v != 0 {
				return -4068, "Position side cannot be changed if there exists position."
			}
		}
	}
	if a.openOrders > 0 {
		return -4067, "Position side cannot be changed if there exists open orders."
	}
	a.hedge = hedge
	return 0, ""
}

// Order applies a market order: it returns the venue error code and message ("" = filled) and records the order.
func (a *PositionModeAccount) Order(symbol, side, positionSide string, reduceOnly bool, qty float64) (int, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	code, msg := a.check(symbol, side, positionSide, reduceOnly, qty)
	rec := PositionModeOrder{Symbol: symbol, Side: side, PositionSide: positionSide, ReduceOnly: reduceOnly, Qty: qty, Code: code}
	if code != 0 {
		a.Refused = append(a.Refused, rec)
		return code, msg
	}
	a.Orders = append(a.Orders, rec)
	buy := strings.EqualFold(side, "buy")
	switch {
	case !a.hedge && buy:
		a.net[symbol] += qty
	case !a.hedge:
		a.net[symbol] -= qty
	case strings.EqualFold(positionSide, "long") && buy:
		a.long[symbol] += qty
	case strings.EqualFold(positionSide, "long"):
		a.long[symbol] -= qty
	case buy:
		a.short[symbol] -= qty
	default:
		a.short[symbol] += qty
	}
	return 0, ""
}

func (a *PositionModeAccount) check(symbol, side, positionSide string, reduceOnly bool, qty float64) (int, string) {
	buy := strings.EqualFold(side, "buy")
	ps := strings.ToUpper(positionSide)
	if !a.hedge {
		if ps == "LONG" || ps == "SHORT" {
			return -4061, "Order's position side does not match user's setting."
		}
		net := a.net[symbol]
		if reduceOnly && (buy && net >= 0 || !buy && net <= 0 || qty > absf(net)) {
			return -2022, "ReduceOnly Order is rejected."
		}
		return 0, ""
	}
	if ps != "LONG" && ps != "SHORT" {
		return -4061, "Order's position side does not match user's setting."
	}
	if reduceOnly {
		return -1106, "Parameter 'reduceonly' sent when not required."
	}
	closing := ps == "LONG" && !buy || ps == "SHORT" && buy
	if closing {
		held := a.long[symbol]
		if ps == "SHORT" {
			held = a.short[symbol]
		}
		if qty > held+1e-12 {
			return -2022, "ReduceOnly Order is rejected."
		}
	}
	return 0, ""
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// BinanceHandler serves the account as the USD-M endpoints the Binance adapter calls: GET and POST
// positionSide/dual and POST order (market orders, filled at once). Paths are matched by suffix, so one handler
// serves any host prefix. Parameters are read from the query string or a form body.
func (a *PositionModeAccount) BinanceHandler() Handler {
	reply := func(code int, msg string, body any) Reply {
		if code != 0 {
			raw, _ := json.Marshal(map[string]any{"code": code, "msg": msg})
			return Reply{Status: 400, Body: string(raw)}
		}
		raw, _ := json.Marshal(body)
		return OK(string(raw))
	}
	return func(r *Req) Reply {
		form, _ := url.ParseQuery(r.Query)
		if body, err := url.ParseQuery(r.Body); err == nil {
			for k, v := range body {
				form[k] = v
			}
		}
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.Path, "/positionSide/dual"):
			return reply(0, "", map[string]any{"dualSidePosition": a.Hedged()})
		case r.Method == "POST" && strings.HasSuffix(r.Path, "/positionSide/dual"):
			want, _ := strconv.ParseBool(form.Get("dualSidePosition"))
			code, msg := a.Switch(want)
			return reply(code, msg, map[string]any{"code": 200, "msg": "success"})
		case r.Method == "POST" && strings.HasSuffix(r.Path, "/order"):
			qty, _ := strconv.ParseFloat(form.Get("quantity"), 64)
			reduce, _ := strconv.ParseBool(form.Get("reduceOnly"))
			code, msg := a.Order(form.Get("symbol"), form.Get("side"), form.Get("positionSide"), reduce, qty)
			return reply(code, msg, map[string]any{"orderId": 1, "symbol": form.Get("symbol"), "clientOrderId": form.Get("newClientOrderId"),
				"status": "FILLED", "type": "MARKET", "side": strings.ToUpper(form.Get("side")), "positionSide": strings.ToUpper(form.Get("positionSide")),
				"executedQty": form.Get("quantity"), "origQty": form.Get("quantity"), "avgPrice": "100", "cumQuote": fmt.Sprint(qty * 100), "price": "0", "reduceOnly": reduce})
		}
		return Reply{Status: 404, Body: `{"code":-1,"msg":"not found"}`}
	}
}
