package gate

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*Gate)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *Gate) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodServerTime, params, "server_time")
}
