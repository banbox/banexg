package mexc

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	MethodSpotServerTime = "spotServerTime"
	MethodFutServerTime  = "contractServerTime"
)

var _ banexg.ServerClockFetcher = (*MEXC)(nil)

// FetchServerTime reads the venue clock. Spot allows recvWindow (default 5 s) behind and 1 s ahead, futures 10 s either way.
// https://mexcdevelop.github.io/apidocs/spot_v3_en/#check-server-time and /apidocs/contract_v1_en/
func (e *MEXC) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _ := e.GetArgsMarketType(args, "")
	delete(args, banexg.ParamMarket)
	if marketType == banexg.MarketSpot {
		return e.ServerTimeBy(MethodSpotServerTime, "serverTime", time.Millisecond, args)
	}
	return e.ServerTimeBy(MethodFutServerTime, "data", time.Millisecond, args)
}
