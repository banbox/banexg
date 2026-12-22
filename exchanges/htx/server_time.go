package htx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*HTX)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *HTX) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodServerTime, params, "data")
}
