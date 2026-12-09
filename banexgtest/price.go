package banexgtest

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// PriceMap is banexg.LastPrices as symbol -> price, for one symbol or (symbol "") all.
func PriceMap(v banexg.Venue, symbol string, params map[string]interface{}) (map[string]float64, *errs.Error) {
	var symbols []string
	if symbol != "" {
		symbols = []string{symbol}
	}
	list, err := banexg.LastPrices(v, symbols, params)
	if err != nil {
		return nil, err
	}
	res := make(map[string]float64, len(list))
	for _, it := range list {
		res[it.Symbol] = it.Price
	}
	return res, nil
}
