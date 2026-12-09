package hyperliquid

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// floatToWire renders a number the way the exchange expects it in order/price/size fields:
// at most 8 decimals, no trailing zeros, no exponent.
func floatToWire(x float64) (string, error) {
	text := strconv.FormatFloat(x, 'f', 8, 64)
	if back, _ := strconv.ParseFloat(text, 64); math.Abs(back-x) >= 1e-12 {
		return "", fmt.Errorf("number %v cannot be represented with 8 decimals", x)
	}
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if text == "-0" || text == "" {
		text = "0"
	}
	return text, nil
}

// orderSpec is the request form of one order in a bulk order/modify action.
type orderSpec struct {
	asset      int
	isBuy      bool
	price, amt float64
	reduceOnly bool
	cloid      string
	tif        string  // Gtc/Ioc/Alo for plain limit orders
	trigPx     float64 // > 0 for trigger (tp/sl) orders
	tpsl       string  // tp or sl
	trigMarket bool
}

// wire builds the order wire in the SDK field order: a b p s r t [c].
func (o *orderSpec) wire() (omap, error) {
	px, err := floatToWire(o.price)
	if err != nil {
		return nil, err
	}
	sz, err := floatToWire(o.amt)
	if err != nil {
		return nil, err
	}
	var typ omap
	if o.trigPx > 0 {
		tpx, err := floatToWire(o.trigPx)
		if err != nil {
			return nil, err
		}
		typ = omap{{"trigger", omap{{"isMarket", o.trigMarket}, {"triggerPx", tpx}, {"tpsl", o.tpsl}}}}
	} else {
		typ = omap{{"limit", omap{{"tif", o.tif}}}}
	}
	w := omap{{"a", o.asset}, {"b", o.isBuy}, {"p", px}, {"s", sz}, {"r", o.reduceOnly}, {"t", typ}}
	if o.cloid != "" {
		w = append(w, kv{"c", o.cloid})
	}
	return w, nil
}

func orderAction(wires []interface{}, grouping string) omap {
	return omap{{"type", "order"}, {"orders", wires}, {"grouping", grouping}}
}
