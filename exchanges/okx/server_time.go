package okx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*OKX)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *OKX) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodServerTime, params, "data", "0", "ts")
}
