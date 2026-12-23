package htx

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	MethodSpotServerTime = "spotServerTime"
	MethodSwapServerTime = "swapServerTime"
)

var _ banexg.ServerClockFetcher = (*HTX)(nil)

// FetchServerTime reads the venue clock. The signed Timestamp has second resolution and about a minute of tolerance.
// https://huobiapi.github.io/docs/spot/v1/en/#get-current-timestamp and /docs/usdt_swap/v1/en/
func (e *HTX) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _ := e.GetArgsMarketType(args, "")
	delete(args, banexg.ParamMarket)
	if marketType == banexg.MarketSpot || marketType == banexg.MarketMargin {
		return e.ServerTimeBy(MethodSpotServerTime, "data", time.Millisecond, args)
	}
	return e.ServerTimeBy(MethodSwapServerTime, "ts", time.Millisecond, args)
}
