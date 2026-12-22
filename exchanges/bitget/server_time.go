package bitget

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*Bitget)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *Bitget) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodServerTime, params, "data", "serverTime")
}
