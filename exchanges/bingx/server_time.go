package bingx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*BingX)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *BingX) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodServerTime, params, "data", "serverTime")
}
