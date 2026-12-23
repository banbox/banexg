package banexg

import (
	"slices"
	"strings"

	"github.com/banbox/banexg/errs"
)

// PopPriceType reads params[ParamPriceType] of a kline request. served lists the price series the venue offers for
// the market besides trade candles; "" is returned for trade candles (also asked as PriceTypeLast). Any other known
// series is CodeNotSupport, so trade candles are never returned in place of another series. The pre-rename key
// "price" is refused with CodeParamInvalid instead of being ignored.
func PopPriceType(venue string, args map[string]interface{}, served ...string) (string, *errs.Error) {
	if err := RejectRenamed(args, "price", ParamPriceType); err != nil {
		return "", err
	}
	raw, ok := args[ParamPriceType]
	delete(args, ParamPriceType)
	if !ok || raw == nil {
		return "", nil
	}
	name, ok := raw.(string)
	if !ok {
		return "", errs.NewMsg(errs.CodeParamInvalid, "%s must be a string", ParamPriceType)
	}
	switch name = strings.TrimSpace(name); name {
	case "", PriceTypeLast:
		return "", nil
	case "premium", "premium_index":
		name = PriceTypePremiumIndex
	case PriceTypeMark, PriceTypeIndex, PriceTypePremiumIndex, PriceTypeMid, PriceTypeBid, PriceTypeAsk:
	default:
		return "", errs.NewMsg(errs.CodeParamInvalid, "unsupported kline price type: %s", name)
	}
	if !slices.Contains(served, name) {
		return "", errs.NewMsg(errs.CodeNotSupport, "%s has no %s klines for this market", venue, name)
	}
	return name, nil
}

// ClearVolume zeroes the trade figures of mark/index/premium klines: some venues repeat the traded volume on them.
func ClearVolume(klines []*Kline) {
	for _, k := range klines {
		k.Volume, k.Quote, k.BuyVolume, k.TradeNum = 0, 0, 0, 0
	}
}
