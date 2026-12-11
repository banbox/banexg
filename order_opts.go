package banexg

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// OrderOpt is a set of the standard CreateOrder/EditOrder options (keys of params) an adapter supports.
type OrderOpt uint32

const (
	OrdClientID      OrderOpt = 1 << iota // ParamClientOrderId
	OrdTif                                // ParamTimeInForce
	OrdPostOnly                           // ParamPostOnly
	OrdReduceOnly                         // ParamReduceOnly
	OrdTrigger                            // ParamTriggerPrice
	OrdSLTP                               // ParamStopLossPrice, ParamTakeProfitPrice (attached to the order)
	OrdCost                               // ParamCost: quote amount of a market order
	OrdPosSide                            // ParamPositionSide
	OrdOffset                             // ParamOffset
	OrdSession                            // ParamSession
	OrdGTD                                // ParamGoodTillDate
	OrdPosID                              // ParamPositionId
	OrdTifDefault                         // like OrdTif, and an absent timeInForce becomes DefaultTif(market) (what PopTif did)
	OrdTriggerBy                          // ParamTriggerBy
	OrdTriggerDir                         // ParamTriggerDirection
	OrdTrailing                           // ParamTrailingDistance, ParamCallbackRate, ParamTrailingStep, ParamTrailing, ParamActivationPrice
	OrdSLTPDistance                       // ParamStopLossDistance, ParamTakeProfitDistance
	OrdSlippage                           // ParamSlippage
	OrdPriceBound                         // ParamPriceBound
	OrdSTP                                // ParamSelfTradePrevention
	OrdTag                                // ParamTag
	OrdComment                            // ParamComment
	OrdClosePosition                      // ParamClosePosition
)

// Values of ParamTriggerBy (the price that fires a trigger order) and ParamTriggerDirection (it fires when that
// price crosses the trigger upwards or downwards).
const (
	TriggerByLast  = "last"
	TriggerByMark  = "mark"
	TriggerByIndex = "index"
	TriggerByBid   = "bid"
	TriggerByAsk   = "ask"
	TriggerByMid   = "mid"

	TriggerUp   = "up"
	TriggerDown = "down"
)

// OrderOpts are the standard options popped from the params of CreateOrder. Zero means not given.
type OrderOpts struct {
	ClientOrderID string
	// TimeInForce is upper-cased; empty when not given, unless OrdTifDefault asks for DefaultTif(market). With
	// OrdPostOnly the post-only spellings PO/GTX become PostOnly (leaving it empty) and PostOnly excludes IOC/FOK.
	TimeInForce         string
	PostOnly            bool
	ReduceOnly          bool
	TriggerPrice        float64
	StopLossPrice       float64
	TakeProfitPrice     float64
	Cost                float64
	PositionSide        string // PosSideLong/PosSideShort/PosSideBoth
	Offset              string // OffsetOpen/OffsetClose/...
	Session             string // OrdSession*; empty is the regular session only
	GoodTillDate        int64  // unix ms, 0 when not given
	PositionID          string // position/deal to close or protect (hedged forex/CFD)
	TriggerBy           string // TriggerBy*
	TriggerDirection    string // TriggerUp/TriggerDown
	TrailingDistance    float64
	CallbackRate        float64 // percent: 1 = 1%
	TrailingStep        float64
	Trailing            bool
	ActivationPrice     float64
	StopLossDistance    float64
	TakeProfitDistance  float64
	Slippage            float64 // ratio: 0.01 = 1%
	PriceBound          float64 // absolute worst price of a market order
	SelfTradePrevention string  // venue-native mode
	Tag                 string  // label
	Comment             string  // free text
	ClosePosition       bool
}

// PopTriggerBy pops ParamTriggerBy and translates it with the venue's table; "" when absent.
func PopTriggerBy(args map[string]interface{}, native map[string]string) (string, *errs.Error) {
	v, err := utils.StrictMapVal(args, ParamTriggerBy, "")
	delete(args, ParamTriggerBy)
	if err != nil || v == "" {
		return "", err
	}
	res, ok := native[v]
	if !ok {
		return "", errs.NewMsg(errs.CodeNotSupport, "%s %q is not supported, use one of %v", ParamTriggerBy, v, slices.Sorted(maps.Keys(native)))
	}
	return res, nil
}

// popOpt pops key from args into dst (a pointer to string, float64, bool or int64), converting as utils.Coerce. A
// value that cannot be converted, or a non-zero value when the option is not supported, is an error.
func popOpt(name string, args map[string]interface{}, key string, dst any, supported bool) *errs.Error {
	v, ok := args[key]
	if !ok {
		return nil
	}
	delete(args, key)
	var zero bool
	switch p := dst.(type) {
	case *string:
		if *p, ok = v.(string); !ok && key == ParamPositionId { // numeric position ids are common
			*p, ok = utils.Coerce[string](v)
		}
		zero = *p == ""
		// "both" is the only position of a one-way venue: accept and ignore it there
		if key == ParamPositionSide && !supported && strings.EqualFold(*p, PosSideBoth) {
			*p, zero = "", true
		}
	case *float64:
		*p, ok = utils.Coerce[float64](v)
		zero = *p == 0
	case *bool:
		*p, ok = utils.Coerce[bool](v)
		zero = !*p
	case *int64:
		*p, ok = utils.Coerce[int64](v)
		zero = *p == 0
	}
	if !ok {
		if key == ParamTriggerDirection {
			return errs.NewMsg(errs.CodeParamInvalid, "option %s must be %q or %q, got %T %v", key, TriggerUp, TriggerDown, v, v)
		}
		return errs.NewMsg(errs.CodeParamInvalid, "option %s should be %s, got %T", key, strings.TrimPrefix(fmt.Sprintf("%T", dst), "*"), v)
	}
	if !zero && !supported {
		return errs.NewMsg(errs.CodeNotSupport, "option %s is not supported by %s", key, name)
	}
	return nil
}

// ParseOrderOpts pops the standard options from args and checks them once for every adapter: a wrong value type,
// an invalid value, or an option the adapter does not list in supported (with a non-zero value), is an error naming
// the key, so nothing is silently dropped. Other keys stay in args for the adapter. m picks the default time in force.
func (e *Exchange) ParseOrderOpts(args map[string]interface{}, m *Market, supported OrderOpt) (*OrderOpts, *errs.Error) {
	var o OrderOpts
	dropRedundantHedgeOpt(args, supported)
	for _, f := range []struct {
		key string
		opt OrderOpt
		dst any
	}{
		{ParamClientOrderId, OrdClientID, &o.ClientOrderID},
		{ParamTimeInForce, OrdTif | OrdTifDefault, &o.TimeInForce},
		{ParamPostOnly, OrdPostOnly, &o.PostOnly},
		{ParamReduceOnly, OrdReduceOnly, &o.ReduceOnly},
		{ParamTriggerPrice, OrdTrigger, &o.TriggerPrice},
		{ParamStopLossPrice, OrdSLTP, &o.StopLossPrice},
		{ParamTakeProfitPrice, OrdSLTP, &o.TakeProfitPrice},
		{ParamCost, OrdCost, &o.Cost},
		{ParamPositionSide, OrdPosSide, &o.PositionSide},
		{ParamOffset, OrdOffset, &o.Offset},
		{ParamSession, OrdSession, &o.Session},
		{ParamGoodTillDate, OrdGTD, &o.GoodTillDate},
		{ParamPositionId, OrdPosID, &o.PositionID},
		{ParamTriggerBy, OrdTriggerBy, &o.TriggerBy},
		{ParamTriggerDirection, OrdTriggerDir, &o.TriggerDirection},
		{ParamTrailingDistance, OrdTrailing, &o.TrailingDistance},
		{ParamCallbackRate, OrdTrailing, &o.CallbackRate},
		{ParamTrailingStep, OrdTrailing, &o.TrailingStep},
		{ParamTrailing, OrdTrailing, &o.Trailing},
		{ParamActivationPrice, OrdTrailing, &o.ActivationPrice},
		{ParamStopLossDistance, OrdSLTPDistance, &o.StopLossDistance},
		{ParamTakeProfitDistance, OrdSLTPDistance, &o.TakeProfitDistance},
		{ParamSlippage, OrdSlippage, &o.Slippage},
		{ParamPriceBound, OrdPriceBound, &o.PriceBound},
		{ParamSelfTradePrevention, OrdSTP, &o.SelfTradePrevention},
		{ParamTag, OrdTag, &o.Tag},
		{ParamComment, OrdComment, &o.Comment},
		{ParamClosePosition, OrdClosePosition, &o.ClosePosition},
	} {
		if err := popOpt(e.Name, args, f.key, f.dst, supported&f.opt != 0); err != nil {
			return nil, err
		}
	}
	for _, f := range []struct {
		key, val string
		valid    []string
	}{
		{ParamSession, o.Session, []string{OrdSessionRegular, OrdSessionExt, OrdSessionNight, OrdSessionAll}},
		{ParamTriggerBy, o.TriggerBy, []string{TriggerByLast, TriggerByMark, TriggerByIndex, TriggerByBid, TriggerByAsk, TriggerByMid}},
		{ParamTriggerDirection, o.TriggerDirection, []string{TriggerUp, TriggerDown}},
	} {
		if f.val != "" && !slices.Contains(f.valid, f.val) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "option %s %q is invalid, use one of %v", f.key, f.val, f.valid)
		}
	}
	if min(o.TriggerPrice, o.StopLossPrice, o.TakeProfitPrice) < 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "trigger, stop loss and take profit prices cannot be negative")
	}
	o.PositionSide = strings.ToLower(o.PositionSide)
	if o.TimeInForce = strings.ToUpper(o.TimeInForce); o.TimeInForce == "" && supported&OrdTifDefault != 0 {
		o.TimeInForce = e.DefaultTif(m)
	}
	if supported&OrdPostOnly != 0 {
		switch tif := o.TimeInForce; {
		case tif == TimeInForcePO || tif == TimeInForceGTX:
			o.PostOnly, o.TimeInForce = true, ""
		case o.PostOnly && (tif == TimeInForceIOC || tif == TimeInForceFOK):
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s conflicts with %s %s", ParamPostOnly, ParamTimeInForce, tif)
		}
	}
	return &o, nil
}

// IsMarketOrder reports an order type that executes at market, so it never carries a limit price.
func IsMarketOrder(odType string) bool {
	return odType == OdTypeMarket || strings.HasSuffix(odType, "_market")
}

// IsTakeProfitOrder reports a take_profit_* order type.
func IsTakeProfitOrder(odType string) bool { return strings.HasPrefix(odType, "take_profit") }

// IsTriggerOrder reports a stop_* or take_profit_* order type.
func IsTriggerOrder(odType string) bool {
	return strings.HasPrefix(odType, "stop") || IsTakeProfitOrder(odType)
}

// CheckLimitPrice requires a price for limit and *_limit orders: some venues turn a missing price into a market order.
func CheckLimitPrice(odType string, price float64) *errs.Error {
	if price <= 0 && (odType == OdTypeLimit || strings.HasSuffix(odType, "_limit")) {
		return errs.NewMsg(errs.CodeParamRequired, "price is required for %s orders", odType)
	}
	return nil
}

// TypeTriggers returns the stop loss and take profit prices with ParamTriggerPrice assigned by the order type:
// take_profit_* makes it a take profit, every other type a stop. Two prices for one kind, or a stop_*/take_profit_*
// order that only carries the price of the other kind, is ParamInvalid.
func (o *OrderOpts) TypeTriggers(odType string) (sl, tp float64, err *errs.Error) {
	sl, tp = o.StopLossPrice, o.TakeProfitPrice
	own, other, key := &sl, tp, ParamStopLossPrice
	if IsTakeProfitOrder(odType) {
		own, other, key = &tp, sl, ParamTakeProfitPrice
	}
	if o.TriggerPrice != 0 {
		if *own != 0 {
			return 0, 0, errs.NewMsg(errs.CodeParamInvalid, "pass only one of %s/%s", ParamTriggerPrice, key)
		}
		*own = o.TriggerPrice
	}
	if IsTriggerOrder(odType) && *own == 0 && other != 0 {
		return 0, 0, errs.NewMsg(errs.CodeParamInvalid, "%s orders take %s or %s", odType, ParamTriggerPrice, key)
	}
	return sl, tp, nil
}

// OneTrigger is TypeTriggers for venues that take one trigger per order: price is 0 when there is none (an error
// for stop_*/take_profit_* types), takeProfit tells which kind it is.
func (o *OrderOpts) OneTrigger(odType string) (price float64, takeProfit bool, err *errs.Error) {
	sl, tp, err := o.TypeTriggers(odType)
	switch {
	case err != nil:
		return 0, false, err
	case sl != 0 && tp != 0:
		return 0, false, errs.NewMsg(errs.CodeParamInvalid, "an order takes one trigger (%s/%s/%s); create two orders",
			ParamTriggerPrice, ParamStopLossPrice, ParamTakeProfitPrice)
	case sl+tp == 0 && IsTriggerOrder(odType):
		return 0, false, errs.NewMsg(errs.CodeParamRequired, "%s needs %s", odType, ParamTriggerPrice)
	}
	return sl + tp, tp != 0, nil
}

// CheckReduceSide rejects reduceOnly on the side that opens the given hedge position: venues with hedge mode
// express reducing by positionSide and would otherwise open, or reduce the opposite position.
func CheckReduceSide(side string, o *OrderOpts) *errs.Error {
	if o.ReduceOnly && (o.PositionSide == PosSideLong && side == OdSideBuy || o.PositionSide == PosSideShort && side == OdSideSell) {
		return errs.NewMsg(errs.CodeParamInvalid, "%s %s with %s %s opens the position, it cannot be %s", ParamPositionSide,
			o.PositionSide, "side", side, ParamReduceOnly)
	}
	return nil
}

// RejectRenamed fails when params carry a renamed key (pairs of old, new), so it is never silently ignored.
func RejectRenamed(args map[string]interface{}, pairs ...string) *errs.Error {
	for i := 0; i+1 < len(pairs); i += 2 {
		if _, ok := args[pairs[i]]; ok {
			return errs.NewMsg(errs.CodeParamInvalid, "param %s was renamed, use %s", pairs[i], pairs[i+1])
		}
	}
	return nil
}

// dropRedundantHedgeOpt lets a caller that knows the full position intent of an order on a two-sided (hedged)
// instrument send both ParamOffset and ParamPositionSide: a venue expresses a hedged order with one of them (an
// open/close flag, or a long/short position side), so the one the venue has no field for is dropped when the other
// is given and supported. A venue that supports neither still rejects them, and a single option is never dropped.
func dropRedundantHedgeOpt(args map[string]interface{}, supported OrderOpt) {
	set := func(key string) bool {
		v, ok := args[key]
		if !ok {
			return false
		}
		s, isStr := v.(string)
		return !isStr || s != ""
	}
	if !set(ParamOffset) || !set(ParamPositionSide) {
		return
	}
	switch {
	case supported&OrdOffset == 0 && supported&OrdPosSide != 0:
		delete(args, ParamOffset)
	case supported&OrdPosSide == 0 && supported&OrdOffset != 0:
		delete(args, ParamPositionSide)
	}
}
