package bex

import (
	"maps"
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type FuncNewExchange = func(map[string]interface{}) (banexg.Venue, *errs.Error)

// Entry is a registered venue: exchange, broker or read-only data vendor.
type Entry struct {
	Name   string
	Assets []string // asset classes it covers: banexg.AssetCrypto/AssetStock/AssetFuture/AssetForex/AssetBond ...
	New    FuncNewExchange
	zero   any // typed nil adapter pointer: lets capabilities be checked without creating an instance
}

var newExgs map[string]*Entry

// reg builds the registry entry of an adapter constructor.
func reg[T banexg.Venue](fn func(map[string]interface{}) (T, *errs.Error), assets ...string) *Entry {
	var zero T
	return &Entry{Assets: assets, zero: zero, New: func(options map[string]interface{}) (banexg.Venue, *errs.Error) {
		return fn(options)
	}}
}

// Supports reports whether a registered venue has capability (or bundle) T. No instance is created, so it is cheap
// and needs no credentials: bex.Supports[banexg.OrderTrader]("tushare") == false.
func Supports[T any](name string) bool {
	e, ok := newExgs[name]
	if !ok {
		return false
	}
	_, ok = e.zero.(T)
	return ok
}

// Find lists the venues that have capability T and cover any of the asset classes (all classes when none is given),
// sorted by name. It is how callers tell data sources from trading venues:
//
//	bex.Find[banexg.OHLCVFetcher](banexg.AssetStock)   // everything that serves stock klines
//	bex.Find[banexg.OrderTrader](banexg.AssetStock)    // stock brokers only
//	bex.Find[banexg.Venue]()                           // all registered names
func Find[T any](assets ...string) []*Entry {
	var res []*Entry
	for _, name := range slices.Sorted(maps.Keys(newExgs)) {
		e := newExgs[name]
		if _, ok := e.zero.(T); !ok {
			continue
		}
		if len(assets) == 0 || slices.ContainsFunc(assets, func(a string) bool { return slices.Contains(e.Assets, a) }) {
			res = append(res, e)
		}
	}
	return res
}

// NewAs creates a venue and asserts it has capability (or bundle) T, e.g.
// bex.NewAs[banexg.TradingVenue]("binance", nil).
func NewAs[T any](name string, options map[string]interface{}) (T, *errs.Error) {
	v, err := New(name, options)
	if err != nil {
		var zero T
		return zero, err
	}
	return banexg.As[T](v)
}

// ClientOrderOf returns the client order id builder of a registered venue without creating an instance (the id
// layout is a property of the venue, not of an account); nil when the venue is unknown or has none.
func ClientOrderOf(name string) banexg.ClientOrderCapability {
	e, ok := newExgs[name]
	if !ok {
		return nil
	}
	c, _ := e.zero.(banexg.ClientOrderCapability)
	return c
}

// ClientOrderTraitsOf returns the client order id reuse facts of a registered venue without creating an instance;
// ok is false when the venue is unknown or declares none.
func ClientOrderTraitsOf(name string) (banexg.ClientOrderTraits, bool) {
	e, ok := newExgs[name]
	if !ok {
		return banexg.ClientOrderTraits{}, false
	}
	c, ok := e.zero.(banexg.ClientOrderTraitsCapability)
	if !ok {
		return banexg.ClientOrderTraits{}, false
	}
	return c.ClientOrderTraits(), true
}
