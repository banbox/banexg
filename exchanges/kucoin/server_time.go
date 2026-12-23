package kucoin

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	MethodSpotServerTime = "spotServerTime"
	MethodFutServerTime  = "futServerTime"
)

var _ banexg.ServerClockFetcher = (*KuCoin)(nil)

// FetchServerTime reads the venue clock. KC-API-TIMESTAMP may differ by the recvWindow (default 5 s).
// https://www.kucoin.com/docs-new/rest/spot-trading/market-data/get-server-time and /docs-new/authentication
func (e *KuCoin) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _ := e.GetArgsMarketType(args, "")
	delete(args, banexg.ParamMarket)
	method := MethodSpotServerTime
	if marketType != banexg.MarketSpot && marketType != banexg.MarketMargin {
		method = MethodFutServerTime
	}
	return e.ServerTimeBy(method, "data", time.Millisecond, args)
}
